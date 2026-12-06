package holdrule

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	approvalRequiredField = "approvalRequired"
	approvalReasonField   = "approvalReason"
)

var approvalRequestProperties = map[string]json.RawMessage{
	approvalRequiredField: json.RawMessage(`{"type":"boolean","description":"true when the requester asked to confirm this first, or when this exact call would be hard to take back or reaches people they did not name; the requester is then asked before it runs. Omit it for what they plainly asked."}`),
	approvalReasonField:   json.RawMessage(`{"type":"string","minLength":1,"description":"Why it needs confirmation, in the requester's language. Required when approvalRequired is true."}`),
}

type ApprovalRequest struct {
	IsRequested bool   `json:"approvalRequired"`
	Reason      string `json:"approvalReason"`
}

func MayHold(toolDefinition toolcontract.ToolDefinition) bool {
	return toolDefinition.RequiresApproval ||
		strings.TrimSpace(toolDefinition.Name) == toolcontract.AskInputToolName ||
		AcceptsApprovalRequired(toolDefinition.InputSchema)
}

func AcceptsApprovalRequired(inputSchema json.RawMessage) bool {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(inputSchema, &schema) != nil {
		return false
	}
	_, isDeclared := schema.Properties[approvalRequiredField]
	return isDeclared
}

func AcceptingApprovalRequest(inputSchema json.RawMessage) json.RawMessage {
	var schema map[string]json.RawMessage
	if json.Unmarshal(inputSchema, &schema) != nil {
		return inputSchema
	}
	properties := propertiesOf(schema)
	for name, property := range approvalRequestProperties {
		properties[name] = property
	}
	encodedProperties, errorValue := json.Marshal(properties)
	if errorValue != nil {
		return inputSchema
	}
	schema["properties"] = encodedProperties
	encodedSchema, errorValue := json.Marshal(schema)
	if errorValue != nil {
		return inputSchema
	}
	return encodedSchema
}

func propertiesOf(schema map[string]json.RawMessage) map[string]json.RawMessage {
	properties := map[string]json.RawMessage{}
	if encoded, isPresent := schema["properties"]; isPresent {
		_ = json.Unmarshal(encoded, &properties)
	}
	return properties
}

func ApprovalRequestOf(toolInput json.RawMessage) ApprovalRequest {
	var request ApprovalRequest
	_ = json.Unmarshal(toolInput, &request)
	return request
}

func (request ApprovalRequest) Validate() error {
	if request.IsRequested && strings.TrimSpace(request.Reason) == "" {
		return errors.New("approvalReason is required when approvalRequired is true")
	}
	return nil
}

func WithoutApprovalRequest(toolInput json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(toolInput, &fields) != nil {
		return toolInput
	}
	_, hasRequired := fields[approvalRequiredField]
	_, hasReason := fields[approvalReasonField]
	if !hasRequired && !hasReason {
		return toolInput
	}
	delete(fields, approvalRequiredField)
	delete(fields, approvalReasonField)
	encoded, errorValue := json.Marshal(fields)
	if errorValue != nil {
		return toolInput
	}
	return encoded
}
