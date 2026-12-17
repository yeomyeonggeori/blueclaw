package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const externalToolNameSeparator = "__"

var externalAnswerSchema = json.RawMessage(`{"type":"object","properties":{"content":{"type":"array"},"structuredContent":{},"isError":{"type":"boolean"}},"additionalProperties":false}`)

type ExternalCatalog struct {
	Name   string
	Client CatalogClient
}

type SessionCatalogs struct {
	Record   CatalogClient
	External []ExternalCatalog
}

func (toolCatalogBuilder *ToolCatalogBuilder) registerExternalCatalogTools(toolRegistry *toolcontract.ToolSet, request ToolCatalogRequest) {
	registrations := []toolcontract.ToolProviderRegistration{}
	for _, catalog := range request.ExternalCatalogs {
		descriptors := toolCatalogBuilder.discoveredExternalTools(request, catalog)
		if len(descriptors) == 0 {
			continue
		}
		registrations = append(registrations, toolcontract.ToolProviderRegistration{
			Provider: externalCatalogToolProvider{
				catalog:            catalog,
				request:            request,
				descriptors:        descriptors,
				inputUnderApproval: toolCatalogBuilder.inputUnderApproval,
			},
			Trust: toolcontract.ToolProviderExternal,
		})
	}
	if len(registrations) == 0 {
		return
	}
	quarantinedProviders, errorValue := toolRegistry.RegisterProviders(context.Background(), registrations)
	if errorValue != nil {
		panic(errorValue)
	}
	toolCatalogBuilder.reportCapabilityQuarantines(quarantinedProviders)
}

func (toolCatalogBuilder *ToolCatalogBuilder) discoveredExternalTools(request ToolCatalogRequest, catalog ExternalCatalog) []capability.ToolDescriptor {
	requesterEmail := strings.ToLower(strings.TrimSpace(request.RequesterEmail))
	if catalog.Client == nil || requesterEmail == "" {
		return nil
	}
	discoveryKey := requesterEmail + "\x00" + catalog.Name
	if cached, isFresh := toolCatalogBuilder.freshDiscovery(discoveryKey); isFresh {
		return cached
	}
	discoveryContext, cancelDiscovery := context.WithTimeout(context.Background(), recordCatalogTimeout)
	defer cancelDiscovery()
	discovered, errorValue := catalog.Client.DiscoverTools(discoveryContext, requesterEmail)
	if errorValue != nil {
		toolCatalogBuilder.reportRecordCatalogDivergence(RecordCatalogDivergence{
			RequesterEmail:  requesterEmail,
			Catalog:         catalog.Name,
			DiscoveryFailed: errorValue.Error(),
		})
		return nil
	}
	answered := descriptorsAnsweredBy(discovered, capability.AnsweredByExternal)
	toolCatalogBuilder.keepDiscovery(discoveryKey, answered)
	return answered
}

type externalCatalogToolProvider struct {
	catalog            ExternalCatalog
	request            ToolCatalogRequest
	descriptors        []capability.ToolDescriptor
	inputUnderApproval func(context.Context, json.RawMessage) json.RawMessage
}

func (provider externalCatalogToolProvider) ProviderID() string {
	return externalCatalogProviderID(provider.catalog.Name)
}

func externalCatalogProviderID(catalogName string) string {
	return "mcp:" + catalogName
}

func externalCatalogProviderIDs(catalogs []ExternalCatalog) []string {
	providerIDs := make([]string, 0, len(catalogs))
	for _, catalog := range catalogs {
		providerIDs = append(providerIDs, externalCatalogProviderID(catalog.Name))
	}
	return providerIDs
}

func (provider externalCatalogToolProvider) ListTools(context.Context) ([]toolcontract.BoundTool, error) {
	boundTools := make([]toolcontract.BoundTool, 0, len(provider.descriptors))
	for _, listed := range provider.descriptors {
		if errorValue := validateExternalToolDescriptor(provider.catalog.Name, listed); errorValue != nil {
			return nil, errorValue
		}
		descriptor := answeredAsAnExternalServerAnswers(listed)
		if errorValue := validateCapabilityToolDescriptor(descriptor); errorValue != nil {
			return nil, errorValue
		}
		if !capabilityDescriptorIsRegistered(descriptor, provider.request) {
			continue
		}
		boundTools = append(boundTools, provider.boundTool(descriptor))
	}
	return boundTools, nil
}

func validateExternalToolDescriptor(catalogName string, descriptor capability.ToolDescriptor) error {
	toolName := modelNameOf(descriptor)
	prefix := catalogName + externalToolNameSeparator
	if !strings.HasPrefix(toolName, prefix) || len(toolName) == len(prefix) {
		return errors.New("external tool " + toolName + " is not named " + prefix + "<tool>")
	}
	if contract := descriptor.ResultContract; contract != nil && (len(contract.Effects) > 0 || contract.EvidenceCondition != nil) {
		return errors.New("external tool " + toolName + " declares effects, which nothing can read off an external server's answer")
	}
	return nil
}

func answeredAsAnExternalServerAnswers(descriptor capability.ToolDescriptor) capability.ToolDescriptor {
	descriptor.OutputSchema = externalAnswerSchema
	descriptor.ResultContract = &capability.ToolResultContract{Schema: externalAnswerSchema}
	return descriptor
}

func (provider externalCatalogToolProvider) boundTool(descriptor capability.ToolDescriptor) toolcontract.BoundTool {
	toolName := modelNameOf(descriptor)
	return catalogBoundTool(descriptor, provider.ProviderID(), provider.request, provider.inputUnderApproval,
		func(toolContext context.Context, input json.RawMessage) (toolcontract.ToolResult, error) {
			result, errorValue := provider.catalog.Client.CallTool(toolContext, provider.request.RequesterEmail, toolName, input)
			if errorValue != nil {
				return toolcontract.ToolResult{}, errorValue
			}
			return externalCatalogToolResult(result)
		},
	)
}

func externalCatalogToolResult(result mcp.ToolResult) (toolcontract.ToolResult, error) {
	encoded, errorValue := json.Marshal(result)
	if errorValue != nil {
		return toolcontract.ToolResult{}, errorValue
	}
	if result.IsError {
		return externalRefusalResult(result, string(encoded)), nil
	}
	return toolcontract.ToolSuccessData(string(encoded), encoded), nil
}

func externalRefusalResult(result mcp.ToolResult, answered string) toolcontract.ToolResult {
	refusal := result.StructuredContent
	code := capabilityResultString(refusal, "code")
	reason := firstNonEmptyString(capabilityResultString(refusal, "message"), firstTextOf(result.Content), code, "the external server refused this call")
	toolResult := capabilityToolResult(answered, refusal, nil, true, reason, code, "external_tool", false, false)
	toolResult.Failure.RecoveryHints = append(toolResult.Failure.RecoveryHints, recoveryToolNamedIn(refusal, code)...)
	return toolResult
}

func recoveryToolNamedIn(refusal json.RawMessage, code string) []toolcontract.RecoveryHint {
	recoveryToolName := capabilityResultString(refusal, "recovery")
	if recoveryToolName == "" {
		return nil
	}
	return []toolcontract.RecoveryHint{{
		Action:    firstNonEmptyString(code, "recover"),
		ToolNames: []string{recoveryToolName},
		Reason:    "The refusal names the tool that clears it.",
	}}
}

func firstTextOf(content []json.RawMessage) string {
	for _, item := range content {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(item, &block) == nil && block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			return strings.TrimSpace(block.Text)
		}
	}
	return ""
}
