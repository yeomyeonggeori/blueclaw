package holdrule

import (
	"encoding/json"
	"testing"
)

func TestAWriteSchemaLearnsToAskWithoutLosingItsOwnFields(t *testing.T) {
	schema := AcceptingApprovalRequest(json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}`))

	var document struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
	}
	if errorValue := json.Unmarshal(schema, &document); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, name := range []string{"title", approvalRequiredField, approvalReasonField} {
		if _, isDeclared := document.Properties[name]; !isDeclared {
			t.Fatalf("%s is missing from %s", name, schema)
		}
	}
	if len(document.Required) != 1 || document.Required[0] != "title" || document.AdditionalProperties {
		t.Fatalf("the schema's own rules changed: %s", schema)
	}
	if !AcceptsApprovalRequired(schema) {
		t.Fatalf("the gate does not see the request in %s", schema)
	}
}

func TestTheRequestToConfirmIsTakenOffTheInput(t *testing.T) {
	input := WithoutApprovalRequest(json.RawMessage(`{"title":"쓰기","approvalRequired":true,"approvalReason":"확인하고 쓰기"}`))

	if string(input) != `{"title":"쓰기"}` {
		t.Fatalf("the input carried on as %s", input)
	}
}

func TestAnInputWithoutTheRequestIsLeftAsItCame(t *testing.T) {
	given := json.RawMessage(`{"title":"쓰기", "note":"그대로"}`)

	if input := WithoutApprovalRequest(given); string(input) != string(given) {
		t.Fatalf("the input was rewritten to %s", input)
	}
}

func TestARequestToConfirmNeedsItsReason(t *testing.T) {
	for _, testCase := range []struct {
		request   ApprovalRequest
		isRefused bool
	}{
		{ApprovalRequest{IsRequested: true}, true},
		{ApprovalRequest{IsRequested: true, Reason: " "}, true},
		{ApprovalRequest{IsRequested: true, Reason: "되돌리기 어렵다"}, false},
		{ApprovalRequest{Reason: "쓰이지 않는 이유"}, false},
		{ApprovalRequest{}, false},
	} {
		if isRefused := testCase.request.Validate() != nil; isRefused != testCase.isRefused {
			t.Fatalf("%+v refused=%v, expected %v", testCase.request, isRefused, testCase.isRefused)
		}
	}
}

func TestTheRequestIsReadFromTheInput(t *testing.T) {
	request := ApprovalRequestOf(json.RawMessage(`{"title":"쓰기","approvalRequired":true,"approvalReason":"물어보고 하라고 했다"}`))

	if !request.IsRequested || request.Reason != "물어보고 하라고 했다" {
		t.Fatalf("read %+v", request)
	}
}
