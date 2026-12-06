package agentruntime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/access"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate/holdrule"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/security"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func capabilityToolIdempotencyKey(toolContext context.Context, descriptor CapabilityToolDescriptor) string {
	if !descriptor.Idempotency.Supported {
		return ""
	}
	taskRunID := strings.TrimSpace(toolcontract.TaskRunIDFromContext(toolContext))
	observationID := strings.TrimSpace(toolcontract.ObservationIDFromContext(toolContext))
	if taskRunID == "" || observationID == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(taskRunID + ":" + observationID + ":" + strings.TrimSpace(descriptor.CanonicalName)))
	return hex.EncodeToString(digest[:])
}

func (toolCatalogBuilder *ToolCatalogBuilder) registerCapabilityTools(
	toolRegistry *toolcontract.ToolSet,
	request ToolCatalogRequest,
) {
	provider := capabilityToolProvider{
		toolCatalogBuilder: toolCatalogBuilder,
		request:            request,
		descriptors: toolCatalogBuilder.withoutToolNamesAlreadyRegistered(
			toolRegistry,
			toolCatalogBuilder.capabilityToolDefinitions(),
		),
	}
	quarantinedProviders, errorValue := toolRegistry.RegisterProviders(context.Background(), []toolcontract.ToolProviderRegistration{{
		Provider: provider,
		Trust:    toolcontract.ToolProviderExternal,
	}})
	if errorValue != nil {
		panic(errorValue)
	}
	toolCatalogBuilder.reportCapabilityQuarantines(quarantinedProviders)
}

type ShadowedCapabilityTool struct {
	CanonicalName string
	ModelName     string
}

func (toolCatalogBuilder *ToolCatalogBuilder) withoutToolNamesAlreadyRegistered(
	toolRegistry *toolcontract.ToolSet,
	descriptors []capability.ToolDescriptor,
) []capability.ToolDescriptor {
	kept := make([]capability.ToolDescriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		modelName := modelNameOf(descriptor)
		if toolRegistry.IsRegistered(modelName) {
			toolCatalogBuilder.reportShadowedCapabilityTool(ShadowedCapabilityTool{
				CanonicalName: strings.TrimSpace(descriptor.CanonicalName),
				ModelName:     modelName,
			})
			continue
		}
		kept = append(kept, descriptor)
	}
	return kept
}

func (toolCatalogBuilder *ToolCatalogBuilder) reportShadowedCapabilityTool(shadowedTool ShadowedCapabilityTool) {
	if toolCatalogBuilder.capabilityToolShadowReporter == nil {
		return
	}
	toolCatalogBuilder.capabilityToolShadowReporter(shadowedTool)
}

func (toolCatalogBuilder *ToolCatalogBuilder) reportCapabilityQuarantines(quarantinedProviders []toolcontract.QuarantinedToolProvider) {
	if toolCatalogBuilder.capabilityQuarantineReporter == nil {
		return
	}
	for _, quarantinedProvider := range quarantinedProviders {
		toolCatalogBuilder.capabilityQuarantineReporter(quarantinedProvider)
	}
}

func (toolCatalogBuilder *ToolCatalogBuilder) invokeCapabilityOperation(toolContext context.Context, operation string, toolDescriptor CapabilityToolDescriptor, request ToolCatalogRequest, requestedInput json.RawMessage) (toolcontract.ToolResult, error) {
	rawInput, toolFailure := inputToCarryOut(toolCatalogBuilder.inputUnderApproval(toolContext, requestedInput))
	if toolFailure != nil {
		return *toolFailure, nil
	}
	var response struct {
		Provider        string                        `json:"provider"`
		SelectedBackend string                        `json:"selectedBackend"`
		ToolName        string                        `json:"toolName"`
		Outcome         string                        `json:"outcome"`
		Effects         []toolcontract.ResourceEffect `json:"effects"`
		Content         string                        `json:"content"`
		IsError         bool                          `json:"isError"`
		Status          string                        `json:"status"`
		Message         string                        `json:"message"`
		ErrorCode       string                        `json:"errorCode"`
		FailureStage    string                        `json:"failureStage"`
		Retryable       bool                          `json:"retryable"`
		SafeRetry       bool                          `json:"safeRetry"`
		Result          json.RawMessage               `json:"result"`
	}
	if !access.CanAccess(access.Request{PersonAccess: request.PersonAccess, Action: access.ActionExecute, Resource: toolDescriptor.PolicyResource}) {
		return toolcontract.ToolFailureResult(toolcontract.FailurePermissionDenied, toolcontract.FailureCodes.AccessDenied, "capability_access", "current account cannot execute this tool"), nil
	}
	if unexpected := unexpectedCapabilityInputFields(toolDescriptor.InputSchema, rawInput); len(unexpected) > 0 {
		return capabilityUnexpectedInputFailure(operation, toolDescriptor, unexpected), nil
	}
	preparedPayload, toolFailure, errorValue := toolCatalogBuilder.prepareCapabilityToolInput(toolContext, operation, request, rawInput)
	if toolFailure != nil {
		return *toolFailure, nil
	}
	if errorValue != nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "capability_input", errorValue.Error()), nil
	}
	toolInput := preparedPayload.Input
	if missing := missingRequiredCapabilityInputFields(toolDescriptor.InputSchema, toolInput); len(missing) > 0 {
		return capabilityMissingInputFailure(operation, toolDescriptor, missing), nil
	}
	errorValue = toolCatalogBuilder.capabilityClient.PostJSONWithin(toolContext, toolCatalogBuilder.capabilityInvocationLimit(toolDescriptor), "/v1/tools/"+url.PathEscape(operation)+"/invoke", capabilityToolRequest(toolContext, toolDescriptor, request, preparedPayload), &response)
	if errorValue != nil {
		return toolcontract.ToolResult{}, errorValue
	}
	isError := response.IsError || response.Status == "error" || response.Status == "denied"
	if errorValue := validateCapabilityResultIdentity(operation, response.Provider, response.SelectedBackend, response.ToolName, response.Outcome, isError); errorValue != nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureExternalService, toolcontract.FailureCodes.OperationFailed, "capability_result_identity", errorValue.Error()), nil
	}
	content := strings.TrimSpace(response.Content)
	if content == "" && len(response.Result) > 0 {
		content = string(capabilityResultWithoutAttachmentBytes(response.Result))
	}
	result := capabilityToolResult(content, response.Result, response.Effects, isError, response.Message, response.ErrorCode, response.FailureStage, response.Retryable, response.SafeRetry)
	return toolCatalogBuilder.settleApprovalRefusal(toolContext, operation, toolDescriptor, request, rawInput, toolInput, result)
}

func inputToCarryOut(inputUnderApproval json.RawMessage) (json.RawMessage, *toolcontract.ToolResult) {
	if errorValue := holdrule.ApprovalRequestOf(inputUnderApproval).Validate(); errorValue != nil {
		toolFailure := toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "capability_input", errorValue.Error())
		return nil, &toolFailure
	}
	return holdrule.WithoutApprovalRequest(inputUnderApproval), nil
}

func (toolCatalogBuilder *ToolCatalogBuilder) inputUnderApproval(toolContext context.Context, requestedInput json.RawMessage) json.RawMessage {
	holdID := toolcontract.HoldIDFromContext(toolContext)
	taskRunID := toolcontract.TaskRunIDFromContext(toolContext)
	if holdID == "" || taskRunID == "" || toolCatalogBuilder.taskRunService == nil {
		return requestedInput
	}
	for _, hold := range holdrecord.Holds(toolCatalogBuilder.taskRunService.ListTaskEvent(taskRunID)) {
		if hold.ID == holdID {
			return hold.Call.ApprovedInput()
		}
	}
	return requestedInput
}

func (toolCatalogBuilder *ToolCatalogBuilder) settleApprovalRefusal(toolContext context.Context, operation string, toolDescriptor CapabilityToolDescriptor, request ToolCatalogRequest, rawInput json.RawMessage, toolInput json.RawMessage, result toolcontract.ToolResult) (toolcontract.ToolResult, error) {
	if result.Failure == nil || !result.Failure.RequiresApproval || request.ToolCallGate == nil || toolcontract.HoldIDFromContext(toolContext) != "" {
		return result, nil
	}
	review, errorValue := request.ToolCallGate.ReviewToolCall(approvalgate.WithRefusalTarget(toolContext, refusalApprovalTarget(result)), toolcontract.ToolInvocation{
		ToolName: toolDescriptor.Name,
		Input:    toolInput,
	}, toolcontract.ToolDefinition{
		Name:                toolDescriptor.Name,
		RequiresApproval:    true,
		SideEffectClass:     toolDescriptor.SideEffectClass,
		ApprovalQuotedField: toolDescriptor.ApprovalQuotedField,
	})
	if errorValue != nil {
		return result, nil
	}
	if !review.MayProceed {
		return review.Result, nil
	}
	if review.HoldID == "" {
		return result, nil
	}
	return toolCatalogBuilder.invokeCapabilityOperation(toolcontract.WithHoldID(toolContext, review.HoldID), operation, toolDescriptor, request, rawInput)
}

func refusalApprovalTarget(result toolcontract.ToolResult) approvalgate.ApprovalTarget {
	var refusal struct {
		ApprovalTarget approvalgate.ApprovalTarget `json:"approvalTarget"`
	}
	_ = json.Unmarshal(result.Output.Data, &refusal)
	return refusal.ApprovalTarget
}

func validateCapabilityResultIdentity(operation string, provider string, selectedBackend string, toolName string, outcome string, isError bool) error {
	if strings.TrimSpace(provider) == "" || strings.TrimSpace(selectedBackend) == "" {
		return errors.New("capability result provider and selectedBackend are required")
	}
	if strings.TrimSpace(toolName) != strings.TrimSpace(operation) {
		return errors.New("capability result toolName does not match the invoked operation")
	}
	expectedOutcome := "succeeded"
	if isError {
		expectedOutcome = "failed"
	}
	if strings.TrimSpace(outcome) != expectedOutcome && !(isError && strings.TrimSpace(outcome) == "denied") {
		return errors.New("capability result outcome does not match its status")
	}
	return nil
}

const capabilityCatalogMaxDepth = 4

func capabilityCatalogParameters(inputSchema json.RawMessage) string {
	fields := capabilityCatalogObjectFields(inputSchema, 0)
	if fields == "" {
		return ""
	}
	return "{ " + fields + " }"
}

func capabilityCatalogObjectFields(objectSchema json.RawMessage, depth int) string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if json.Unmarshal(objectSchema, &schema) != nil || len(schema.Properties) == 0 {
		return ""
	}
	requiredParameter := map[string]bool{}
	for _, name := range schema.Required {
		requiredParameter[name] = true
	}
	requiredNames := []string{}
	optionalNames := []string{}
	for name := range schema.Properties {
		if requiredParameter[name] {
			requiredNames = append(requiredNames, name)
		} else {
			optionalNames = append(optionalNames, name)
		}
	}
	sort.Strings(requiredNames)
	sort.Strings(optionalNames)
	fields := []string{}
	for _, name := range requiredNames {
		fields = append(fields, name+" "+capabilityCatalogFieldType(schema.Properties[name], depth)+" (required)")
	}
	for _, name := range optionalNames {
		fields = append(fields, name+" "+capabilityCatalogFieldType(schema.Properties[name], depth))
	}
	return strings.Join(fields, ", ")
}

func capabilityCatalogFieldType(property json.RawMessage, depth int) string {
	var document struct {
		Type  string            `json:"type"`
		Enum  []json.RawMessage `json:"enum"`
		Items json.RawMessage   `json:"items"`
	}
	if json.Unmarshal(property, &document) != nil {
		return "value"
	}
	if len(document.Enum) > 0 {
		return "enum(" + strings.Join(capabilityCatalogEnumValues(document.Enum), "|") + ")"
	}
	fieldType := strings.TrimSpace(document.Type)
	if fieldType == "object" && depth < capabilityCatalogMaxDepth {
		if nested := capabilityCatalogObjectFields(property, depth+1); nested != "" {
			return "object{ " + nested + " }"
		}
	}
	if fieldType == "array" && depth < capabilityCatalogMaxDepth && len(document.Items) > 0 {
		return "array[" + capabilityCatalogFieldType(document.Items, depth+1) + "]"
	}
	if fieldType != "" {
		return fieldType
	}
	return "value"
}

func capabilityCatalogBaseType(property json.RawMessage) string {
	var document struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(property, &document) == nil && strings.TrimSpace(document.Type) != "" {
		return document.Type
	}
	return "value"
}

func capabilityCatalogEnumValues(values []json.RawMessage) []string {
	rendered := make([]string, 0, len(values))
	for _, value := range values {
		var text string
		if json.Unmarshal(value, &text) == nil {
			rendered = append(rendered, text)
			continue
		}
		rendered = append(rendered, strings.TrimSpace(string(value)))
	}
	return rendered
}

func missingRequiredCapabilityInputFields(inputSchema json.RawMessage, toolInput json.RawMessage) []string {
	if len(inputSchema) == 0 {
		return nil
	}
	var schema struct {
		Required []string `json:"required"`
	}
	if json.Unmarshal(inputSchema, &schema) != nil || len(schema.Required) == 0 {
		return nil
	}
	input := map[string]json.RawMessage{}
	if len(toolInput) > 0 {
		json.Unmarshal(toolInput, &input)
	}
	missing := []string{}
	for _, field := range schema.Required {
		if value, exists := input[field]; !exists || isEmptyCapabilityInputValue(value) {
			missing = append(missing, field)
		}
	}
	return missing
}

func unexpectedCapabilityInputFields(inputSchema json.RawMessage, toolInput json.RawMessage) []string {
	var schema struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if json.Unmarshal(inputSchema, &schema) != nil || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		return nil
	}
	input := map[string]json.RawMessage{}
	if json.Unmarshal(toolInput, &input) != nil {
		return nil
	}
	unexpected := []string{}
	for fieldName := range input {
		if _, isAllowed := schema.Properties[fieldName]; !isAllowed {
			unexpected = append(unexpected, fieldName)
		}
	}
	sort.Strings(unexpected)
	return unexpected
}

func isEmptyCapabilityInputValue(value json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(value))
	return trimmed == "" || trimmed == "null" || trimmed == `""` || trimmed == "{}" || trimmed == "[]"
}

func capabilityMissingInputFailure(operation string, toolDescriptor CapabilityToolDescriptor, missing []string) toolcontract.ToolResult {
	message := operation + " needs these input fields: " + strings.Join(missing, ", ") + ". Call " + operation + " with a JSON object containing them. See inputSkeleton in this failure's data for a fillable template."
	result := toolcontract.ToolFailureData(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "capability_input", message, capabilityInputSkeletonData(toolDescriptor.InputSchema, missing))
	if result.Failure == nil {
		return result
	}
	result.Failure.Retryable = true
	result.Failure.SafeRetry = true
	result.Failure.FailureClass = "schema"
	result.Failure.RetryPolicy = "different_input"
	result.Failure.RecoveryHints = []toolcontract.RecoveryHint{{
		Action:    "Retry " + operation + " with real values for required fields: " + capabilityRequiredInputDescription(toolDescriptor.InputSchema, missing) + ".",
		ToolNames: []string{operation},
		Reason:    "Input schema for " + operation + ": " + capabilityCatalogParameters(toolDescriptor.InputSchema) + ". Never send an empty input.",
	}}
	return result
}

func capabilityUnexpectedInputFailure(operation string, toolDescriptor CapabilityToolDescriptor, unexpected []string) toolcontract.ToolResult {
	allowedFields := capabilityInputFieldNames(toolDescriptor.InputSchema)
	message := operation + " does not accept these input fields: " + strings.Join(unexpected, ", ") + ". Call " + operation + " using only these fields: " + strings.Join(allowedFields, ", ") + "."
	result := toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "capability_input", message)
	if result.Failure == nil {
		return result
	}
	result.Failure.Retryable = true
	result.Failure.SafeRetry = true
	result.Failure.FailureClass = "schema"
	result.Failure.RetryPolicy = "different_input"
	result.Failure.RecoveryHints = []toolcontract.RecoveryHint{{
		Action:    "Retry " + operation + " using only the operation's declared input fields.",
		ToolNames: []string{operation},
		Reason:    "Input schema for " + operation + ": " + capabilityCatalogParameters(toolDescriptor.InputSchema) + ".",
	}}
	return result
}

func capabilityInputFieldNames(inputSchema json.RawMessage) []string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(inputSchema, &schema) != nil {
		return nil
	}
	fieldNames := make([]string, 0, len(schema.Properties))
	for fieldName := range schema.Properties {
		fieldNames = append(fieldNames, fieldName)
	}
	sort.Strings(fieldNames)
	return fieldNames
}

func capabilityInputNotObjectFailure(operation string, toolDescriptor CapabilityToolDescriptor) toolcontract.ToolResult {
	requiredFields := requiredFieldsFromSchema(toolDescriptor.InputSchema)
	message := operation + " requires input to be an object. Call " + operation + " with one JSON object, written directly or inside a string, not null and not prose. See inputSkeleton in this failure's data for a fillable template."
	result := toolcontract.ToolFailureData(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "capability_input", message, capabilityInputSkeletonData(toolDescriptor.InputSchema, requiredFields))
	if result.Failure == nil {
		return result
	}
	result.Failure.Retryable = true
	result.Failure.SafeRetry = true
	result.Failure.FailureClass = "schema"
	result.Failure.RetryPolicy = "different_input"
	result.Failure.RecoveryHints = []toolcontract.RecoveryHint{{
		Action:    "Retry " + operation + " with one JSON object, written directly or inside a string, holding that operation's fields.",
		ToolNames: []string{operation},
		Reason:    "Input schema for " + operation + ": " + capabilityCatalogParameters(toolDescriptor.InputSchema) + ".",
	}}
	return result
}

func requiredFieldsFromSchema(inputSchema json.RawMessage) []string {
	var schema struct {
		Required []string `json:"required"`
	}
	if json.Unmarshal(inputSchema, &schema) != nil {
		return nil
	}
	return schema.Required
}

func (toolCatalogBuilder *ToolCatalogBuilder) capabilityToolDescriptorByName(operation string) (CapabilityToolDescriptor, bool) {
	for _, toolDescriptor := range toolCatalogBuilder.capabilityToolDefinitions() {
		if strings.TrimSpace(toolDescriptor.Name) == operation {
			return toolDescriptor, true
		}
	}
	return CapabilityToolDescriptor{}, false
}

func (toolCatalogBuilder *ToolCatalogBuilder) capabilityRequestForOperation(toolContext context.Context, operation string, request ToolCatalogRequest, input json.RawMessage) (map[string]any, error) {
	descriptor, isFound := toolCatalogBuilder.capabilityToolDescriptorByName(operation)
	if !isFound {
		return nil, errors.New("capability descriptor is not registered: " + operation)
	}
	return capabilityToolRequest(toolContext, descriptor, request, preparedCapabilityToolPayload{Input: input}), nil
}

func capabilityRequiredInputDescription(inputSchema json.RawMessage, requiredFields []string) string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	json.Unmarshal(inputSchema, &schema)
	descriptions := []string{}
	for _, field := range requiredFields {
		descriptions = append(descriptions, field+" "+capabilityCatalogBaseType(schema.Properties[field]))
	}
	return strings.Join(descriptions, ", ")
}

func capabilityInputSkeletonData(inputSchema json.RawMessage, requiredFields []string) json.RawMessage {
	if len(requiredFields) == 0 {
		return nil
	}
	encoded, errorValue := json.Marshal(map[string]any{"inputSkeleton": capabilityInputSkeleton(inputSchema, requiredFields)})
	if errorValue != nil {
		return nil
	}
	return encoded
}

func capabilityInputSkeleton(inputSchema json.RawMessage, requiredFields []string) map[string]string {
	var schema struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
	}
	json.Unmarshal(inputSchema, &schema)
	skeleton := map[string]string{}
	for _, field := range requiredFields {
		property := schema.Properties[field]
		fieldType := firstNonEmptyString(property.Type, "value")
		description := strings.TrimSpace(property.Description)
		if description == "" {
			skeleton[field] = "<" + fieldType + ">"
			continue
		}
		skeleton[field] = "<" + fieldType + ": " + description + ">"
	}
	return skeleton
}

func capabilityToolAvailability(toolDescriptor CapabilityToolDescriptor, request ToolCatalogRequest) toolcontract.ToolAvailability {
	switch strings.TrimSpace(toolDescriptor.Availability.State) {
	case "not_allowed":
		return toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityDenied, Reason: toolDescriptor.Availability.Reason}
	case "not_connected", "not_ready":
		return toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityUnavailable, Reason: toolDescriptor.Availability.Reason}
	case "ok":
	default:
		return toolcontract.ToolAvailability{}
	}
	if !access.CanAccess(access.Request{PersonAccess: request.PersonAccess, Action: access.ActionExecute, Resource: toolDescriptor.PolicyResource}) {
		return toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityDenied, Reason: "access denied"}
	}
	return toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityAvailable}
}

func capabilityToolResult(content string, data json.RawMessage, effects []toolcontract.ResourceEffect, isFailed bool, message string, errorCode string, failureStage string, retryable bool, safeRetry bool) toolcontract.ToolResult {
	result := toolcontract.ToolResult{
		Output:          toolcontract.ToolOutput{Content: content, Data: data},
		Effects:         append([]toolcontract.ResourceEffect{}, effects...),
		Attachments:     capabilityAttachments(data),
		RecoveryActions: capabilityRecoveryActions(data),
	}
	if !isFailed {
		return result
	}
	resolvedErrorCode := firstNonEmptyString(errorCode, capabilityResultString(data, "errorCode"), toolcontract.FailureCodes.OperationFailed.String())
	canonicalErrorCode := toolcontract.CanonicalFailureCode(toolcontract.FailureCode(resolvedErrorCode))
	result.Failure = &toolcontract.ToolFailure{
		Kind:             capabilityFailureKind(canonicalErrorCode),
		Code:             canonicalErrorCode,
		Stage:            firstNonEmptyString(failureStage, capabilityResultString(data, "failureStage"), "capability_invoke"),
		UserSafeSummary:  firstNonEmptyString(message, capabilityResultString(data, "message"), content),
		RequiresApproval: strings.TrimSpace(resolvedErrorCode) == "approval_required",
		Retryable:        retryable || capabilityResultBoolean(data, "retryable"),
		SafeRetry:        safeRetry || capabilityResultBoolean(data, "safeRetry"),
		RecoveryHints:    capabilityRecoveryHints(data),
	}
	return result
}

func capabilityFailureKind(errorCode string) toolcontract.FailureKind {
	switch strings.TrimSpace(errorCode) {
	case toolcontract.FailureCodes.AccessDenied.String():
		return toolcontract.FailurePermissionDenied
	case toolcontract.FailureCodes.InvalidInput.String():
		return toolcontract.FailureInvalidInput
	case toolcontract.FailureCodes.RateLimited.String():
		return toolcontract.FailureRateLimited
	case toolcontract.FailureCodes.NotFound.String():
		return toolcontract.FailureNotFound
	case toolcontract.FailureCodes.Unavailable.String():
		return toolcontract.FailureDependencyUnavailable
	case toolcontract.FailureCodes.PolicyBlocked.String():
		return toolcontract.FailurePolicyBlocked
	case toolcontract.FailureCodes.InteractionRequired.String():
		return toolcontract.FailureInteractionRequired
	default:
		return toolcontract.FailureExternalService
	}
}

type preparedCapabilityToolPayload struct {
	Input     json.RawMessage
	Transport map[string]any
}

func capabilityToolRequest(toolContext context.Context, descriptor CapabilityToolDescriptor, request ToolCatalogRequest, payload preparedCapabilityToolPayload) map[string]any {
	contextDocument := map[string]any{
		"requesterPersonID":       request.RequesterPersonID,
		"requesterEmail":          request.RequesterEmail,
		"requesterName":           request.RequesterName,
		"requesterPlatformUserID": request.RequesterPlatformUserID,
		"taskSource":              string(request.TaskSource),
		"isScheduledRun":          request.IsScheduledRun,
		"conversationID":          request.DeliveryConversationID,
		"conversationType":        request.ConversationType,
		"channelID":               request.ConversationChannelID,
		"channelName":             request.ConversationChannelName,
		"replyTargetID":           request.ReplyTargetID,
		"platform":                request.Platform,
	}
	if !request.ScheduledRun.IsEmpty() {
		contextDocument["scheduledRun"] = request.ScheduledRun
	}
	// A tool that hands a person's name back has to write it the way the answer
	// will be read: a name recorded given name first is read family name first
	// in Korean.
	if responseLanguage := toolcontract.ResponseLanguageFromContext(toolContext); responseLanguage != "" {
		contextDocument["responseLanguage"] = responseLanguage
	}
	if holdID := toolcontract.HoldIDFromContext(toolContext); holdID != "" {
		contextDocument["holdID"] = holdID
		contextDocument["taskRunID"] = toolcontract.TaskRunIDFromContext(toolContext)
	}
	requestDocument := map[string]any{
		"toolName":       descriptor.CanonicalName,
		"input":          payload.Input,
		"idempotencyKey": capabilityToolIdempotencyKey(toolContext, descriptor),
		"context":        contextDocument,
	}
	if len(payload.Transport) > 0 {
		requestDocument["transport"] = payload.Transport
	}
	if descriptor.PrivacyClass != "" {
		requestDocument["privacyClass"] = descriptor.PrivacyClass
	}
	if descriptor.RequiresUserPresence {
		requestDocument["requiresUserPresence"] = true
	}
	if descriptor.TimeoutSecond > 0 {
		requestDocument["timeoutSecond"] = descriptor.TimeoutSecond
	}
	return requestDocument
}

func (toolCatalogBuilder *ToolCatalogBuilder) prepareCapabilityToolInput(toolContext context.Context, toolName string, request ToolCatalogRequest, toolInput json.RawMessage) (preparedCapabilityToolPayload, *toolcontract.ToolResult, error) {
	if capabilityToolReadsAWorkspaceFile(toolName) {
		return toolCatalogBuilder.prepareWorkspaceFileRead(toolContext, toolName, request, toolInput)
	}
	if toolCatalogBuilder.capabilityToolCarriesWorkspaceAttachments(toolName) {
		return toolCatalogBuilder.prepareWorkspaceAttachments(toolContext, toolName, request, toolInput)
	}
	if capabilityToolNeedsWorkspacePath(toolName) {
		input, errorValue := toolCatalogBuilder.resolveCapabilityWorkspacePathInput(toolContext, toolName, request, toolInput)
		return preparedCapabilityToolPayload{Input: input}, nil, errorValue
	}
	return preparedCapabilityToolPayload{Input: toolInput}, nil, nil
}

// A capability reads a person's file by being handed its content, never by
// being told where to find it: capabilityd runs as root beside the workspace and
// has no identity to become, while the requester's own does — so the read
// happens here, as them, and POSIX answers whether they may have it.
func capabilityToolReadsAWorkspaceFile(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "document_read", "image_read":
		return true
	default:
		return false
	}
}

const mostWorkspaceFileBytesCarried = 16 << 20

// A file posted to a channel leaves the company, so who may send it is the
// sharpest version of the same question, answered the same way: the requester
// reads it or nobody does. Which tools carry files is written in the contract:
// any capability whose input schema declares the attachments field of
// workspace file paths has them read here, as the requester, and handed over
// as content.
func (toolCatalogBuilder *ToolCatalogBuilder) capabilityToolCarriesWorkspaceAttachments(toolName string) bool {
	descriptor, isFound := toolCatalogBuilder.capabilityToolDescriptorByName(strings.TrimSpace(toolName))
	if !isFound {
		return false
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	json.Unmarshal(descriptor.InputSchema, &schema)
	_, hasAttachments := schema.Properties["attachments"]
	return hasAttachments
}

func (toolCatalogBuilder *ToolCatalogBuilder) prepareWorkspaceAttachments(toolContext context.Context, toolName string, request ToolCatalogRequest, toolInput json.RawMessage) (preparedCapabilityToolPayload, *toolcontract.ToolResult, error) {
	inputDocument := map[string]any{}
	if len(toolInput) > 0 {
		if errorValue := json.Unmarshal(toolInput, &inputDocument); errorValue != nil {
			return preparedCapabilityToolPayload{}, nil, errorValue
		}
	}
	namedPaths, _ := inputDocument["attachments"].([]any)
	if len(namedPaths) == 0 {
		return preparedCapabilityToolPayload{Input: toolInput}, nil, nil
	}
	workspaceActor, toolFailure := toolCatalogBuilder.workspaceActorForRequest(toolContext, request)
	if toolFailure != nil {
		return preparedCapabilityToolPayload{}, toolFailure, nil
	}
	carriedFiles := []map[string]any{}
	for _, namedPath := range namedPaths {
		path, _ := namedPath.(string)
		if strings.TrimSpace(path) == "" {
			continue
		}
		content, errorValue := workspaceActor.ReadFile(toolContext, toolCatalogBuilder.nativeRequesterPath(request, path), mostWorkspaceFileBytesCarried)
		if errorValue != nil {
			failure := actorToolFailure("read_file", toolName, path, errorValue)
			return preparedCapabilityToolPayload{}, &failure, nil
		}
		digest := sha256.Sum256(content)
		carriedFiles = append(carriedFiles, map[string]any{
			"workspacePath": path,
			"filename":      filepath.Base(path),
			"contentBase64": base64.StdEncoding.EncodeToString(content),
			"sha256":        hex.EncodeToString(digest[:]),
		})
	}
	return preparedCapabilityToolPayload{
		Input:     toolInput,
		Transport: map[string]any{"workspaceFiles": carriedFiles},
	}, nil, nil
}

func (toolCatalogBuilder *ToolCatalogBuilder) prepareWorkspaceFileRead(toolContext context.Context, toolName string, request ToolCatalogRequest, toolInput json.RawMessage) (preparedCapabilityToolPayload, *toolcontract.ToolResult, error) {
	input, agentPath, errorValue := toolCatalogBuilder.resolveCapabilityWorkspaceFilePath(toolContext, toolName, request, toolInput)
	if errorValue != nil {
		return preparedCapabilityToolPayload{}, nil, errorValue
	}
	workspaceActor, toolFailure := toolCatalogBuilder.workspaceActorForRequest(toolContext, request)
	if toolFailure != nil {
		return preparedCapabilityToolPayload{}, toolFailure, nil
	}
	if isAttachmentURLReference(agentPath) {
		// A url resolves through the conversation's own record: the attachment
		// must be visible in this conversation or its history — that is the
		// access scope — and resolving imports it, so the read proceeds on the
		// imported workspace path.
		material, resolveError := toolCatalogBuilder.resolveCapabilityAttachmentReference(toolContext, toolName, request, agentPath)
		if resolveError != nil {
			failure := attachmentResolutionFailure(toolName, resolveError)
			return preparedCapabilityToolPayload{}, &failure, nil
		}
		agentPath = material.Path
		input, errorValue = capabilityInputWithPath(input, toolCatalogBuilder.capabilityBridgePath(request, agentPath))
		if errorValue != nil {
			return preparedCapabilityToolPayload{}, nil, errorValue
		}
	}
	content, readError := workspaceActor.ReadFile(toolContext, toolCatalogBuilder.nativeRequesterPath(request, agentPath), mostWorkspaceFileBytesCarried)
	if readError != nil {
		failure := actorToolFailure("read_file", toolName, agentPath, readError)
		return preparedCapabilityToolPayload{}, &failure, nil
	}
	digest := sha256.Sum256(content)
	return preparedCapabilityToolPayload{
		Input: input,
		Transport: map[string]any{
			"workspaceFile": map[string]any{
				"workspacePath": toolCatalogBuilder.capabilityBridgePath(request, agentPath),
				"filename":      filepath.Base(agentPath),
				"contentBase64": base64.StdEncoding.EncodeToString(content),
				"sha256":        hex.EncodeToString(digest[:]),
			},
		},
	}, nil, nil
}

func (toolCatalogBuilder *ToolCatalogBuilder) resolveCapabilityAttachmentReference(toolContext context.Context, toolName string, request ToolCatalogRequest, reference string) (agentcontract.VisibleContextMaterial, error) {
	material, errorValue := resolveReadableAttachmentMaterial(toolContext, request, strings.TrimSpace(reference))
	if errorValue != nil {
		return agentcontract.VisibleContextMaterial{}, errorValue
	}
	return material, validateAttachmentMaterialTool(toolName, material)
}

func capabilityInputWithPath(toolInput json.RawMessage, path string) (json.RawMessage, error) {
	inputDocument := map[string]any{}
	if len(toolInput) > 0 {
		if errorValue := json.Unmarshal(toolInput, &inputDocument); errorValue != nil {
			return nil, errorValue
		}
	}
	inputDocument["path"] = path
	return json.Marshal(inputDocument)
}

func capabilityToolNeedsWorkspacePath(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "document_read", "image_read", "image_generate":
		return true
	default:
		return false
	}
}

func (toolCatalogBuilder *ToolCatalogBuilder) resolveCapabilityWorkspacePathInput(toolContext context.Context, toolName string, request ToolCatalogRequest, toolInput json.RawMessage) (json.RawMessage, error) {
	input, _, errorValue := toolCatalogBuilder.resolveCapabilityWorkspaceFilePath(toolContext, toolName, request, toolInput)
	return input, errorValue
}

func (toolCatalogBuilder *ToolCatalogBuilder) resolveCapabilityWorkspaceFilePath(toolContext context.Context, toolName string, request ToolCatalogRequest, toolInput json.RawMessage) (json.RawMessage, string, error) {
	inputDocument := map[string]any{}
	if len(toolInput) > 0 {
		if errorValue := json.Unmarshal(toolInput, &inputDocument); errorValue != nil {
			return nil, "", errorValue
		}
	}
	path, _ := inputDocument["path"].(string)
	if materialID, _ := inputDocument["materialID"].(string); strings.TrimSpace(materialID) != "" {
		material, errorValue := resolveReadableAttachmentMaterial(toolContext, request, materialID)
		if errorValue != nil {
			return nil, "", errorValue
		}
		if errorValue := validateAttachmentMaterialTool(toolName, material); errorValue != nil {
			return nil, "", errorValue
		}
		path = material.Path
		delete(inputDocument, "materialID")
	}
	if strings.TrimSpace(path) == "" {
		return nil, "", errors.New("path is required")
	}
	inputDocument["path"] = toolCatalogBuilder.capabilityBridgePath(request, path)
	document, errorValue := json.Marshal(inputDocument)
	return document, path, errorValue
}

func nativeBridgePath(path string, identity security.ExecutionIdentity) string {
	trimmedPath := strings.TrimSpace(path)
	if trimmedPath == "~" {
		return identity.HomeDirectoryPath
	}
	if strings.HasPrefix(trimmedPath, "~/") {
		return filepath.Join(identity.HomeDirectoryPath, strings.TrimPrefix(trimmedPath, "~/"))
	}
	if filepath.IsAbs(trimmedPath) {
		return trimmedPath
	}
	return filepath.Join(identity.HomeDirectoryPath, trimmedPath)
}

func (toolCatalogBuilder *ToolCatalogBuilder) nativeRequesterPath(request ToolCatalogRequest, path string) string {
	identity := toolCatalogBuilder.executionIdentityForRequester(request)
	if strings.TrimSpace(identity.HomeDirectoryPath) == "" {
		identity.HomeDirectoryPath = toolCatalogBuilder.workspaceRootPath
	}
	return nativeBridgePath(toolCatalogBuilder.resolveAgentWorkspacePath(path), identity)
}

func (toolCatalogBuilder *ToolCatalogBuilder) capabilityBridgePath(request ToolCatalogRequest, path string) string {
	return toolCatalogBuilder.agentWorkspacePath(toolCatalogBuilder.nativeRequesterPath(request, path))
}

func capabilityAttachments(result json.RawMessage) []toolcontract.FileAttachment {
	if len(result) == 0 {
		return nil
	}
	var attachment capabilityFileAttachment
	if errorValue := json.Unmarshal(result, &attachment); errorValue == nil && attachment.carriesAFile() {
		return []toolcontract.FileAttachment{attachment.agentFileAttachment()}
	}
	var document struct {
		Attachments []capabilityFileAttachment `json:"attachments"`
	}
	if errorValue := json.Unmarshal(result, &document); errorValue != nil {
		return nil
	}
	attachments := []toolcontract.FileAttachment{}
	for _, candidate := range document.Attachments {
		if candidate.carriesAFile() {
			attachments = append(attachments, candidate.agentFileAttachment())
		}
	}
	return attachments
}

func capabilityResultWithoutAttachmentBytes(result json.RawMessage) json.RawMessage {
	var document map[string]json.RawMessage
	if json.Unmarshal(result, &document) != nil {
		return result
	}
	var attachments []map[string]json.RawMessage
	if json.Unmarshal(document["attachments"], &attachments) != nil || len(attachments) == 0 {
		return result
	}
	for _, attachment := range attachments {
		delete(attachment, "contentBase64")
	}
	described, errorValue := json.Marshal(attachments)
	if errorValue != nil {
		return result
	}
	document["attachments"] = described
	readable, errorValue := json.Marshal(document)
	if errorValue != nil {
		return result
	}
	return readable
}

type capabilityFileAttachment struct {
	DevicePath    string `json:"devicePath"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"contentType,omitempty"`
	SizeBytes     int64  `json:"sizeBytes,omitempty"`
	Title         string `json:"title,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
}

func (attachment capabilityFileAttachment) carriesAFile() bool {
	return strings.TrimSpace(attachment.DevicePath) != "" || strings.TrimSpace(attachment.ContentBase64) != ""
}

func (attachment capabilityFileAttachment) agentFileAttachment() toolcontract.FileAttachment {
	return toolcontract.FileAttachment{
		DevicePath:    attachment.DevicePath,
		Filename:      attachment.Filename,
		ContentType:   attachment.ContentType,
		SizeBytes:     attachment.SizeBytes,
		Title:         attachment.Title,
		ContentBase64: attachment.ContentBase64,
	}
}

func capabilityRecoveryActions(result json.RawMessage) []toolcontract.RecoveryAction {
	var document struct {
		Recovery *toolcontract.RecoveryAction `json:"recovery"`
	}
	if json.Unmarshal(result, &document) != nil || document.Recovery == nil {
		return nil
	}
	if strings.TrimSpace(document.Recovery.Kind) == "" {
		return nil
	}
	return []toolcontract.RecoveryAction{*document.Recovery}
}

func capabilityRecoveryHints(result json.RawMessage) []toolcontract.RecoveryHint {
	var document struct {
		RecoveryHints []toolcontract.RecoveryHint  `json:"recoveryHints"`
		Recovery      *toolcontract.RecoveryAction `json:"recovery"`
	}
	if json.Unmarshal(result, &document) != nil {
		return nil
	}
	hints := statedCapabilityRecoveryHints(document.RecoveryHints)
	if document.Recovery == nil || strings.TrimSpace(document.Recovery.Kind) == "" {
		return hints
	}
	return append(hints, toolcontract.RecoveryHint{
		Action: strings.TrimSpace(document.Recovery.Kind),
		Reason: "Capability returned a user-visible recovery action.",
	})
}

func statedCapabilityRecoveryHints(hints []toolcontract.RecoveryHint) []toolcontract.RecoveryHint {
	var statedHints []toolcontract.RecoveryHint
	for _, hint := range hints {
		if strings.TrimSpace(hint.Action) == "" && len(hint.ToolNames) == 0 {
			continue
		}
		statedHints = append(statedHints, hint)
	}
	return statedHints
}

func capabilityResultString(result json.RawMessage, fieldName string) string {
	if len(result) == 0 {
		return ""
	}
	var document map[string]any
	if json.Unmarshal(result, &document) != nil {
		return ""
	}
	value, isString := document[fieldName].(string)
	if !isString {
		return ""
	}
	return strings.TrimSpace(value)
}

func capabilityResultBoolean(result json.RawMessage, fieldName string) bool {
	if len(result) == 0 {
		return false
	}
	var document map[string]any
	if json.Unmarshal(result, &document) != nil {
		return false
	}
	value, isBoolean := document[fieldName].(bool)
	return isBoolean && value
}
