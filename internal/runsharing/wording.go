package runsharing

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type MessageFacts struct {
	Situation        State  `json:"situation"`
	Administrator    string `json:"administrator"`
	Requester        string `json:"requester"`
	Request          string `json:"request,omitempty"`
	ResponseLanguage string `json:"-"`
}

const messageSystemPrompt = `Write one short message a company's assistant sends in a direct message. A task a person gives the assistant is recorded, and an administrator sees only that it happened. To read the rest, the administrator asks and the person decides.
When situation is requested, you write to the requester. Say that the administrator would like to read this task of theirs, naming the task by what request asks for, that agreeing shows what they asked, the answer and what the assistant read and wrote for it, and ask whether to show it. End by saying to answer with the buttons below.
When situation is shared or declined, you write to the administrator one sentence saying that the requester agreed to show the task or decided not to.
Mention yourself only where the message needs it, and then as I. Names are recorded given name first. In a Korean message, write a Hangul name family name first without a space and add 님, so 견본 최 is 최견본 님.
Use only these facts. Do not say why the administrator asks, do not urge either answer, and do not promise what happens next.
` + agentcontract.PeopleReadWhatTheyRecognize

const messageSchemaDocument = `{"type":"object","properties":{"message":{"type":"string"}},"required":["message"],"additionalProperties":false}`

func WordMessage(ctx context.Context, languageModel model.LanguageModelProvider, facts MessageFacts) (string, error) {
	if languageModel == nil {
		return "", errors.New("no language model is configured to word the message")
	}
	encodedFacts, errorValue := json.Marshal(facts)
	if errorValue != nil {
		return "", errorValue
	}
	answer, errorValue := languageModel.GenerateStructuredResponse(ctx, model.StructuredResponseRequest{
		Messages: []model.Message{
			{Role: "system", Content: messageSystemPrompt},
			{Role: "system", Content: agentcontract.ResponseLanguageInstruction(facts.ResponseLanguage)},
			{Role: "user", Content: string(encodedFacts)},
		},
		StructuredOutputSchema: model.StructuredOutputSchema{Name: "run_sharing_message", Document: messageSchemaDocument, IsStrictlyEnforced: true},
	})
	if errorValue != nil {
		return "", errorValue
	}
	var worded struct {
		Message string `json:"message"`
	}
	if errorValue := json.Unmarshal([]byte(answer.Content), &worded); errorValue != nil {
		return "", errorValue
	}
	if message := strings.TrimSpace(worded.Message); message != "" {
		return message, nil
	}
	return "", errors.New("the model worded an empty message")
}
