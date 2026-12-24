package serverquestion

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

func asked(requestedSchema string) agentcontract.ServerQuestion {
	return agentcontract.ServerQuestion{
		RequestState:  "state-1",
		InputRequests: json.RawMessage(`{"approval":{"method":"elicitation/create","params":{"mode":"form","message":"**박예시 미팅**","requestedSchema":` + requestedSchema + `}}}`),
	}
}

func TestAFormWithOneListOfOptionsIsAskedWithTheServersOwnWords(t *testing.T) {
	for name, field := range map[string]string{
		"enum with names": `{"type":"string","title":"허용할까요?","enum":["ALLOW_ONCE","DENY_ONCE"],"enumNames":["이번만 허용","허용 안함"]}`,
		"titled options":  `{"type":"string","title":"허용할까요?","oneOf":[{"const":"ALLOW_ONCE","title":"이번만 허용"},{"const":"DENY_ONCE","title":"허용 안함"}]}`,
	} {
		form, errorValue := Read(asked(`{"type":"object","properties":{"choice":` + field + `}}`))
		if errorValue != nil {
			t.Fatalf("%s: %v", name, errorValue)
		}
		if text := form.Text("calendar"); text != "**calendar**\n\n**박예시 미팅**\n\n허용할까요?" {
			t.Fatalf("%s: the question reads %q", name, text)
		}
		if choices := form.Choices(); !reflect.DeepEqual(choices, []holdrecord.Choice{{Key: "1", Label: "이번만 허용"}, {Key: "2", Label: "허용 안함"}}) {
			t.Fatalf("%s: the options are %+v", name, choices)
		}
		answer, errorValue := form.AnswerWith("2")
		if errorValue != nil {
			t.Fatalf("%s: %v", name, errorValue)
		}
		result := answer.InputResponses["approval"].(*sdkmcp.ElicitResult)
		if answer.RequestState != "state-1" || result.Action != "accept" || !reflect.DeepEqual(result.Content, map[string]any{"choice": "DENY_ONCE"}) {
			t.Fatalf("%s: the server is answered %+v with %+v", name, answer, result)
		}
	}
}

func TestAnOptionWithoutANameIsShownAsItsValue(t *testing.T) {
	form, errorValue := Read(asked(`{"type":"object","properties":{"color":{"type":"string","enum":["빨강","파랑"],"enumNames":["", "하늘"]}}}`))

	if errorValue != nil || form.Choices()[0].Label != "빨강" || form.Choices()[1].Label != "하늘" {
		t.Fatalf("the options are %+v: %v", form.Choices(), errorValue)
	}
}

func TestAFormWithNothingToFillInIsAnApproval(t *testing.T) {
	form, errorValue := Read(asked(`{"type":"object","properties":{}}`))
	if errorValue != nil || len(form.Choices()) != 0 {
		t.Fatalf("the options are %+v: %v", form.Choices(), errorValue)
	}

	answer, errorValue := form.AnswerWith("")

	if errorValue != nil || answer.InputResponses["approval"].(*sdkmcp.ElicitResult).Action != "accept" {
		t.Fatalf("the server is answered %+v: %v", answer, errorValue)
	}
}

func TestAnAnswerNobodyPickedIsNeverSent(t *testing.T) {
	form, errorValue := Read(asked(`{"type":"object","properties":{"choice":{"type":"string","enum":["ALLOW_ONCE"]}}}`))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, choiceKey := range []string{"", "2", "ALLOW_ONCE"} {
		if answer, errorValue := form.AnswerWith(choiceKey); errorValue == nil {
			t.Fatalf("the key %q was answered with %+v", choiceKey, answer)
		}
	}
}

func TestAQuestionNobodyCanPickAnAnswerToIsRefusedByName(t *testing.T) {
	for name, testCase := range map[string]struct {
		question agentcontract.ServerQuestion
		reason   string
	}{
		"typed fields":    {asked(`{"type":"object","properties":{"name":{"type":"string"},"email":{"type":"string","format":"email"}}}`), "asks for email, name"},
		"another address": {agentcontract.ServerQuestion{InputRequests: json.RawMessage(`{"page":{"method":"elicitation/create","params":{"mode":"url","message":"열어 주세요","url":"https://example.com"}}}`)}, "something other than a form"},
		"a model's words": {agentcontract.ServerQuestion{InputRequests: json.RawMessage(`{"draft":{"method":"sampling/createMessage","params":{"messages":[],"maxTokens":10}}}`)}, "something other than a form"},
		"nothing":         {agentcontract.ServerQuestion{InputRequests: json.RawMessage(`{}`)}, "asked 0 things"},
	} {
		if _, errorValue := Read(testCase.question); errorValue == nil || !strings.Contains(errorValue.Error(), testCase.reason) {
			t.Fatalf("%s: read with %v", name, errorValue)
		}
	}
}
