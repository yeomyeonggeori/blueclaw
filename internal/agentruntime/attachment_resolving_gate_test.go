//go:build !nobundledharness

package agentruntime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type reviewedInputGate struct {
	reviewedInput json.RawMessage
}

func (gate *reviewedInputGate) ReviewToolCall(_ context.Context, toolInvocation toolcontract.ToolInvocation, _ toolcontract.ToolDefinition) (toolcontract.ToolCallReview, error) {
	gate.reviewedInput = toolInvocation.Input
	return toolcontract.ToolCallReview{MayProceed: true}, nil
}

func attachmentResolvingGateFixture(t *testing.T) (toolcontract.ToolCallGate, *reviewedInputGate) {
	t.Helper()
	toolCatalogBuilder := capabilityReadTestCatalogBuilder(t)
	toolCatalogBuilder.UseTestCapabilityToolDescriptors(capability.Client{}, []CapabilityToolDescriptor{
		{Name: "crm_record_import", InputSchema: json.RawMessage(`{"type":"object","properties":{"attachments":{"type":"array","items":{"type":"string"}}}}`)},
	})
	innerGate := &reviewedInputGate{}
	return toolCatalogBuilder.gateResolvingAttachments(ToolCatalogRequest{
		ToolCallGate:      innerGate,
		RequesterPersonID: "person-1",
		PersonAccess:      policy.PersonAccess{PersonID: "person-1"},
	}), innerGate
}

func TestTheApprovalOfACallThatNamesAFileSeesWhereTheFileIs(t *testing.T) {
	gate, innerGate := attachmentResolvingGateFixture(t)

	gate.ReviewToolCall(context.Background(), toolcontract.ToolInvocation{ToolName: "crm_record_import", Input: json.RawMessage(`{"attachments":["/workspace/report.md"]}`)}, toolcontract.ToolDefinition{})

	var reviewed struct {
		Attachments []string `json:"attachments"`
	}
	if json.Unmarshal(innerGate.reviewedInput, &reviewed) != nil || len(reviewed.Attachments) != 1 || reviewed.Attachments[0] != "/workspace/report.md" {
		t.Fatalf("the question about a file names the file the call will send, got %s", innerGate.reviewedInput)
	}
}

func TestACallThatNamesNoFileIsReviewedAsItWas(t *testing.T) {
	gate, innerGate := attachmentResolvingGateFixture(t)
	input := json.RawMessage(`{"eventHint":"x"}`)

	gate.ReviewToolCall(context.Background(), toolcontract.ToolInvocation{ToolName: "event_delete", Input: input}, toolcontract.ToolDefinition{})

	if string(innerGate.reviewedInput) != string(input) {
		t.Fatalf("only a tool whose schema names attachments has them resolved, got %s", innerGate.reviewedInput)
	}
}
