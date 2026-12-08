//go:build !nobundledharness

package modelstandin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement/gatewaytest"
	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type playScript struct {
	Key string `json:"key"`
	scriptedDecisions
	Answers map[string]json.RawMessage `json:"answers"`
	Actions []actionScript             `json:"actions"`
}

const unaskedPlaysName = "play"

func (server *Server) scriptPlay(writer http.ResponseWriter, request *http.Request) {
	var play playScript
	if errorValue := decodeStrictly(request, &play); errorValue != nil {
		http.Error(writer, "a play is a key, the decisions about its messages, its answers by schema and its actions: "+errorValue.Error(), http.StatusBadRequest)
		return
	}
	if errorValue := validatePlay(play); errorValue != nil {
		http.Error(writer, errorValue.Error(), http.StatusBadRequest)
		return
	}
	server.mutex.Lock()
	server.plays = append(server.plays, play)
	server.mutex.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

func validatePlay(play playScript) error {
	if strings.TrimSpace(play.Key) == "" {
		return errors.New("a play names the key its messages carry")
	}
	for schemaName, document := range play.Answers {
		if !isJSONObject(document) {
			return fmt.Errorf("the play's answer for %s is not a JSON object", schemaName)
		}
	}
	for _, action := range play.Actions {
		if _, errorValue := scriptedActionDocument(action); errorValue != nil {
			return errorValue
		}
	}
	return nil
}

func (server *Server) playCarriedBy(text string) (playScript, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	latestPosition := -1
	var carried playScript
	for _, play := range server.plays {
		if position := strings.LastIndex(text, play.Key); position > latestPosition {
			latestPosition, carried = position, play
		}
	}
	if latestPosition < 0 {
		return playScript{}, false
	}
	server.askedPlayKeys[carried.Key] = true
	return carried, true
}

func (server *Server) unaskedPlayCount() int {
	count := 0
	for _, play := range server.plays {
		if !server.askedPlayKeys[play.Key] {
			count++
		}
	}
	return count
}

func (play playScript) decisionAnswers(questions map[string]model.DecisionQuestion) (map[string]model.DecisionAnswer, error) {
	if inboundengagement.AsksOnlyGatewayQuestions(questions) {
		return gatewaytest.Answers(questions, play.gatewayOutcome()), nil
	}
	if _, unknownQuestionNames := intaketest.AnswersAndUnknownQuestions(questions, noOutcome); len(unknownQuestionNames) > 0 {
		return nil, fmt.Errorf("the play %s answers no decision question %s", play.Key, strings.Join(unknownQuestionNames, ", "))
	}
	return intaketest.Answers(questions, func(string) intaketest.Outcome { return play.Outcome }), nil
}

func (server *Server) answerFromPlay(writer http.ResponseWriter, request *http.Request, ask Ask, play playScript, document completionRequestDocument) {
	if schemaName := forcedFunctionName(document.ToolChoice); schemaName != "" {
		answer, isScripted := play.Answers[schemaName]
		if !isScripted {
			server.answerStructured(writer, request, ask, schemaName, document)
			return
		}
		ask.SchemaName, ask.AnsweredWith = schemaName, schemaName
		server.record(ask)
		writeJSON(writer, toolCallCompletion(schemaName, string(answer)))
		return
	}
	if len(document.Tools) == 0 {
		server.refuse(writer, ask, "a completion offering no tools names no schema, so no script can answer it")
		return
	}
	ask.SchemaName = llmcalls.AgentActionSchemaName
	action, errorValue := play.nextAction(callsMadeSoFar(document.Messages), ask.OfferedToolNames)
	if errorValue != nil {
		server.refuse(writer, ask, errorValue.Error())
		return
	}
	ask.AnsweredWith = action.ToolName
	server.record(ask)
	writeJSON(writer, toolCallCompletion(action.ToolName, string(action.Arguments)))
}

func (play playScript) nextAction(callsMade int, offeredToolNames []string) (actionScript, error) {
	if callsMade >= len(play.Actions) {
		return actionScript{}, fmt.Errorf("the play %s scripts %d actions and its run has made %d calls", play.Key, len(play.Actions), callsMade)
	}
	action := play.Actions[callsMade]
	if !slices.Contains(offeredToolNames, action.ToolName) {
		return actionScript{}, fmt.Errorf("the play %s calls %s next, which the request did not offer: %s", play.Key, action.ToolName, strings.Join(offeredToolNames, ", "))
	}
	return action, nil
}

func callsMadeSoFar(messages []completionMessageDocument) int {
	count := 0
	for _, message := range messages {
		if message.Role == "assistant" {
			count += len(message.ToolCalls)
		}
	}
	return count
}
