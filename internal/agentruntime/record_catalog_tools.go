package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	recordCatalogProviderID   = "mcp:internkim"
	recordCatalogDiscoveryAge = 5 * time.Minute
	recordCatalogTimeout      = 10 * time.Second
)

type CatalogClient interface {
	DiscoverTools(context.Context, string) ([]capability.ToolDescriptor, error)
	CallTool(context.Context, string, string, json.RawMessage) (mcp.ToolResult, error)
}

type discoveredCatalog struct {
	descriptors  []capability.ToolDescriptor
	discoveredAt time.Time
}

type RecordCatalogDivergence struct {
	RequesterEmail  string
	Catalog         string
	DiscoveredOnly  []string
	StampedOnly     []string
	DiscoveryFailed string
}

func (toolCatalogBuilder *ToolCatalogBuilder) UseRecordCatalogDivergenceReporter(reporter func(RecordCatalogDivergence)) {
	toolCatalogBuilder.recordCatalogDivergenceReporter = reporter
}

func (toolCatalogBuilder *ToolCatalogBuilder) discoveredRecordTools(request ToolCatalogRequest) []capability.ToolDescriptor {
	requesterEmail := strings.ToLower(strings.TrimSpace(request.RequesterEmail))
	if request.RecordCatalog == nil || requesterEmail == "" {
		return nil
	}

	if cached, isFresh := toolCatalogBuilder.freshDiscovery(requesterEmail); isFresh {
		return cached
	}

	discoveryContext, cancelDiscovery := context.WithTimeout(context.Background(), recordCatalogTimeout)
	defer cancelDiscovery()
	discovered, errorValue := request.RecordCatalog.DiscoverTools(discoveryContext, requesterEmail)
	if errorValue != nil {
		toolCatalogBuilder.reportRecordCatalogDivergence(RecordCatalogDivergence{
			RequesterEmail:  requesterEmail,
			DiscoveryFailed: errorValue.Error(),
		})
		return nil
	}

	recordAnswered := descriptorsAnsweredBy(discovered, capability.AnsweredByRecord)
	toolCatalogBuilder.keepDiscovery(requesterEmail, recordAnswered)
	toolCatalogBuilder.reportRecordCatalogDivergence(divergenceBetween(
		requesterEmail,
		discovered,
		toolCatalogBuilder.capabilityToolDefinitions(),
	))
	return recordAnswered
}

func (toolCatalogBuilder *ToolCatalogBuilder) freshDiscovery(discoveryKey string) ([]capability.ToolDescriptor, bool) {
	toolCatalogBuilder.caches.recordCatalogMutex.Lock()
	defer toolCatalogBuilder.caches.recordCatalogMutex.Unlock()
	cached, isKnown := toolCatalogBuilder.caches.recordCatalogByRequester[discoveryKey]
	if !isKnown || time.Since(cached.discoveredAt) > recordCatalogDiscoveryAge {
		return nil, false
	}
	return cached.descriptors, true
}

func (toolCatalogBuilder *ToolCatalogBuilder) keepDiscovery(discoveryKey string, descriptors []capability.ToolDescriptor) {
	toolCatalogBuilder.caches.recordCatalogMutex.Lock()
	defer toolCatalogBuilder.caches.recordCatalogMutex.Unlock()
	if toolCatalogBuilder.caches.recordCatalogByRequester == nil {
		toolCatalogBuilder.caches.recordCatalogByRequester = map[string]discoveredCatalog{}
	}
	toolCatalogBuilder.caches.recordCatalogByRequester[discoveryKey] = discoveredCatalog{
		descriptors:  descriptors,
		discoveredAt: time.Now(),
	}
}

func (toolCatalogBuilder *ToolCatalogBuilder) reportRecordCatalogDivergence(divergence RecordCatalogDivergence) {
	if toolCatalogBuilder.recordCatalogDivergenceReporter == nil {
		return
	}
	if divergence.DiscoveryFailed == "" && len(divergence.DiscoveredOnly) == 0 && len(divergence.StampedOnly) == 0 {
		return
	}
	toolCatalogBuilder.recordCatalogDivergenceReporter(divergence)
}

func descriptorsAnsweredBy(descriptors []capability.ToolDescriptor, answeredBy string) []capability.ToolDescriptor {
	answered := make([]capability.ToolDescriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if strings.TrimSpace(descriptor.AnsweredBy) != answeredBy {
			continue
		}
		answered = append(answered, descriptor)
	}
	return answered
}

func divergenceBetween(
	requesterEmail string,
	discovered []capability.ToolDescriptor,
	stamped []capability.ToolDescriptor,
) RecordCatalogDivergence {
	stampedNames := map[string]bool{}
	for _, descriptor := range stamped {
		stampedNames[modelNameOf(descriptor)] = true
	}
	discoveredNames := map[string]bool{}
	for _, descriptor := range discovered {
		discoveredNames[modelNameOf(descriptor)] = true
	}
	return RecordCatalogDivergence{
		RequesterEmail: requesterEmail,
		DiscoveredOnly: namesMissingFrom(discoveredNames, stampedNames),
		StampedOnly:    namesMissingFrom(stampedNames, discoveredNames),
	}
}

func namesMissingFrom(names map[string]bool, other map[string]bool) []string {
	missing := []string{}
	for name := range names {
		if name != "" && !other[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

func modelNameOf(descriptor capability.ToolDescriptor) string {
	if modelName := strings.TrimSpace(descriptor.ModelName); modelName != "" {
		return modelName
	}
	return strings.TrimSpace(descriptor.Name)
}

type recordCatalogToolProvider struct {
	recordCatalog      CatalogClient
	request            ToolCatalogRequest
	descriptors        []capability.ToolDescriptor
	fileKeeper         answeredFileKeeper
	answered           func(context.Context, string, json.RawMessage, mcp.ToolResult)
	inputUnderApproval func(context.Context, json.RawMessage) json.RawMessage
}

func (provider recordCatalogToolProvider) ProviderID() string {
	return recordCatalogProviderID
}

func (provider recordCatalogToolProvider) ListTools(context.Context) ([]toolcontract.BoundTool, error) {
	boundTools := make([]toolcontract.BoundTool, 0, len(provider.descriptors))
	for _, descriptor := range provider.descriptors {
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

func (provider recordCatalogToolProvider) boundTool(descriptor capability.ToolDescriptor) toolcontract.BoundTool {
	toolName := modelNameOf(descriptor)
	resultContract := capabilityResultContract(descriptor.ResultContract)
	return catalogBoundTool(descriptor, provider.ProviderID(), provider.request, provider.inputUnderApproval,
		func(toolContext context.Context, input json.RawMessage) (toolcontract.ToolResult, error) {
			result, errorValue := provider.recordCatalog.CallTool(toolContext, provider.request.RequesterEmail, toolName, input)
			if errorValue != nil {
				return toolcontract.ToolResult{}, errorValue
			}
			result = provider.fileKeeper.withFilesKept(toolContext, toolName, input, result)
			provider.answered(toolContext, toolName, input, result)
			return recordCatalogToolResult(result, resultContract)
		},
	)
}

func catalogBoundTool(
	descriptor capability.ToolDescriptor,
	providerID string,
	request ToolCatalogRequest,
	inputUnderApproval func(context.Context, json.RawMessage) json.RawMessage,
	call func(context.Context, json.RawMessage) (toolcontract.ToolResult, error),
) toolcontract.BoundTool {
	return boundToolFromDescriptor(
		descriptor,
		providerID+"/"+strings.TrimSpace(descriptor.CanonicalName),
		providerID,
		toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityAvailable},
		func(toolContext context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			if !requesterMayCall(request, descriptor) {
				return toolcontract.ToolFailureResult(
					toolcontract.FailurePermissionDenied,
					toolcontract.FailureCodes.AccessDenied,
					"capability_access",
					"current account cannot execute this tool",
				), nil
			}
			input, toolFailure := inputToCarryOut(inputUnderApproval(toolContext, invocation.Input))
			if toolFailure != nil {
				return *toolFailure, nil
			}
			return call(toolContext, input)
		},
	)
}

func recordCatalogToolResult(
	result mcp.ToolResult,
	resultContract *toolcontract.ToolResultContract,
) (toolcontract.ToolResult, error) {
	encoded, errorValue := json.Marshal(result)
	if errorValue != nil {
		return toolcontract.ToolResult{}, errorValue
	}
	if result.IsError {
		return recordRefusalResult(result.StructuredContent, string(encoded)), nil
	}
	answered := resultInsideTheEnvelope(result.StructuredContent)
	toolResult := toolcontract.ToolSuccessData(string(encoded), answered)
	toolResult.Effects = toolcontract.ProjectResourceEffects(resultContract, answered)
	return toolResult, nil
}

func recordRefusalResult(refusal json.RawMessage, answered string) toolcontract.ToolResult {
	reason := firstNonEmptyString(capabilityResultString(refusal, "error"), capabilityResultString(refusal, "message"), "the record refused this call")
	stage := firstNonEmptyString(capabilityResultString(refusal, "failureStage"), "record_tool")
	return capabilityToolResult(firstNonEmptyString(string(refusal), answered), refusal, nil, true, reason, "", stage, false, false)
}

func resultInsideTheEnvelope(structuredContent json.RawMessage) json.RawMessage {
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if len(structuredContent) == 0 || json.Unmarshal(structuredContent, &envelope) != nil {
		return structuredContent
	}
	if len(envelope.Result) == 0 {
		return structuredContent
	}
	return envelope.Result
}

func (toolCatalogBuilder *ToolCatalogBuilder) recordFileKeeper(request ToolCatalogRequest) answeredFileKeeper {
	return answeredFileKeeper{
		workspaceActorFactory: toolCatalogBuilder.workspaceActorFactory,
		workspaceRootPath:     toolCatalogBuilder.workspaceRootPath,
		personAccess:          requesterPersonAccess(request.RequesterPersonID, request.PersonAccess),
	}
}

func (toolCatalogBuilder *ToolCatalogBuilder) registerRecordCatalogTools(
	toolRegistry *toolcontract.ToolSet,
	request ToolCatalogRequest,
	descriptors []capability.ToolDescriptor,
) {
	if len(descriptors) == 0 {
		return
	}
	quarantinedProviders, errorValue := toolRegistry.RegisterProviders(context.Background(), []toolcontract.ToolProviderRegistration{{
		Provider: recordCatalogToolProvider{
			recordCatalog:      request.RecordCatalog,
			request:            request,
			descriptors:        descriptors,
			fileKeeper:         toolCatalogBuilder.recordFileKeeper(request),
			inputUnderApproval: toolCatalogBuilder.inputUnderApproval,
			answered: func(ctx context.Context, toolName string, input json.RawMessage, result mcp.ToolResult) {
				toolCatalogBuilder.recordAnsweredRecordTool(ctx, request, toolName, input, result)
			},
		},
		Trust: toolcontract.ToolProviderExternal,
	}})
	if errorValue != nil {
		panic(errorValue)
	}
	toolCatalogBuilder.reportCapabilityQuarantines(quarantinedProviders)
}

var errRecordToolUnavailable = errors.New("the requester has no record tool by that name")

func (toolCatalogBuilder *ToolCatalogBuilder) callRecordToolAsRequester(ctx context.Context, request ToolCatalogRequest, toolName string, input json.RawMessage) (mcp.ToolResult, error) {
	if request.RecordCatalog == nil {
		return mcp.ToolResult{}, errRecordToolUnavailable
	}
	descriptor, isDiscovered := discoveredDescriptorNamed(toolCatalogBuilder.discoveredRecordTools(request), toolName)
	if !isDiscovered || !requesterMayCall(request, descriptor) {
		return mcp.ToolResult{}, errRecordToolUnavailable
	}
	result, errorValue := request.RecordCatalog.CallTool(ctx, request.RequesterEmail, toolName, input)
	if errorValue != nil {
		return mcp.ToolResult{}, errorValue
	}
	result = toolCatalogBuilder.recordFileKeeper(request).withFilesKept(ctx, toolName, input, result)
	toolCatalogBuilder.recordAnsweredRecordTool(ctx, request, toolName, input, result)
	return result, nil
}

func discoveredDescriptorNamed(descriptors []capability.ToolDescriptor, toolName string) (capability.ToolDescriptor, bool) {
	for _, descriptor := range descriptors {
		if modelNameOf(descriptor) == toolName {
			return descriptor, true
		}
	}
	return capability.ToolDescriptor{}, false
}
