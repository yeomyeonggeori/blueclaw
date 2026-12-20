//go:build !nobundledharness

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalreply"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement/gatewaytest"
	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const scenarioIgnoringAddressingResponse = `{"target":"anyone","shouldRespond":false,"dutyMatch":false,"dutyName":"","dutyConfidence":0}`

const scenarioDecisionModelName = "scenario-decision-model"

type scenarioTurnScript struct {
	mutex         sync.Mutex
	turnIndex     int
	turnDocuments []string
}

func (turnScript *scenarioTurnScript) beginTurn(turnIndex int, turnDocuments []string) {
	turnScript.mutex.Lock()
	defer turnScript.mutex.Unlock()
	turnScript.turnIndex = turnIndex
	turnScript.turnDocuments = append([]string{}, turnDocuments...)
}

func (turnScript *scenarioTurnScript) next() (string, error) {
	turnScript.mutex.Lock()
	defer turnScript.mutex.Unlock()
	if len(turnScript.turnDocuments) == 0 {
		return "", fmt.Errorf("turn %d asked for a decision its script does not hold", turnScript.turnIndex)
	}
	turnDocument := turnScript.turnDocuments[0]
	turnScript.turnDocuments = turnScript.turnDocuments[1:]
	return turnDocument, nil
}

func (turnScript *scenarioTurnScript) upcoming() (string, bool) {
	turnScript.mutex.Lock()
	defer turnScript.mutex.Unlock()
	if len(turnScript.turnDocuments) == 0 {
		return "", false
	}
	return turnScript.turnDocuments[0], true
}

func (turnScript *scenarioTurnScript) currentTurnIndex() int {
	if turnScript == nil {
		return 0
	}
	turnScript.mutex.Lock()
	defer turnScript.mutex.Unlock()
	return turnScript.turnIndex
}

func (turnScript *scenarioTurnScript) pendingCount() int {
	turnScript.mutex.Lock()
	defer turnScript.mutex.Unlock()
	return len(turnScript.turnDocuments)
}

type scenarioDecisionModel struct {
	turnScript         *scenarioTurnScript
	languageModelTurn  *intaketest.LanguageModelDecisionModel
	addressing         inboundengagement.AddressingDecision
	isAddressingScript bool

	scriptMutex       sync.Mutex
	mutex             sync.Mutex
	decidedOutcome    intaketest.Outcome
	hasDecidedTurn    bool
	decidedTurnNumber int
}

func newScenarioDecisionModel(turnScript *scenarioTurnScript, languageModel model.LanguageModelProvider, addressingResponse string) *scenarioDecisionModel {
	addressing := scenarioAddressingDecision(addressingResponse)
	return &scenarioDecisionModel{
		turnScript: turnScript,
		languageModelTurn: &intaketest.LanguageModelDecisionModel{
			LanguageModel: languageModel,
			ModelName:     scenarioDecisionModelName,
		},
		addressing:         addressing,
		isAddressingScript: strings.TrimSpace(addressingResponse) != "",
	}
}

func (decisionModel *scenarioDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if decisionModel.turnScript == nil {
		return decisionModel.languageModelTurn.Decide(ctx, request)
	}
	if inboundengagement.AsksOnlyGatewayQuestions(request.Questions) {
		return model.DecisionResponse{Answers: gatewaytest.Answers(request.Questions, decisionModel.gatewayOutcome(request)), ModelName: scenarioDecisionModelName}, nil
	}
	decisionModel.scriptMutex.Lock()
	defer decisionModel.scriptMutex.Unlock()
	if intaketest.AsksOnlyAboutTools(request.Questions) {
		if outcome, isScripted := decisionModel.outcomeForTools(); isScripted {
			return decisionModel.answersFrom(request, outcome), nil
		}
	}
	turnDocument, errorValue := decisionModel.turnScript.next()
	if errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	var turnDecision turnclassification.TurnDecision
	if errorValue := json.Unmarshal([]byte(strings.TrimSpace(turnDocument)), &turnDecision); errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	outcome := intaketest.Outcome{TurnDecision: turnDecision}
	decisionModel.rememberDecidedTurn(outcome)
	return decisionModel.answersFrom(request, outcome), nil
}

func (decisionModel *scenarioDecisionModel) outcomeForTools() (intaketest.Outcome, bool) {
	if outcome, isDecidedThisTurn := decisionModel.decidedThisTurn(); isDecidedThisTurn {
		return outcome, true
	}
	if turnDocument, isUpcoming := decisionModel.turnScript.upcoming(); isUpcoming {
		var turnDecision turnclassification.TurnDecision
		if json.Unmarshal([]byte(strings.TrimSpace(turnDocument)), &turnDecision) == nil {
			return intaketest.Outcome{TurnDecision: turnDecision}, true
		}
	}
	return decisionModel.decidedTurn()
}

func (decisionModel *scenarioDecisionModel) decidedThisTurn() (intaketest.Outcome, bool) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	isThisTurn := decisionModel.hasDecidedTurn && decisionModel.decidedTurnNumber == decisionModel.turnScript.currentTurnIndex()
	return decisionModel.decidedOutcome, isThisTurn
}

func (decisionModel *scenarioDecisionModel) answersFrom(request model.DecisionRequest, outcome intaketest.Outcome) model.DecisionResponse {
	return model.DecisionResponse{
		Answers:   intaketest.Answers(request.Questions, func(string) intaketest.Outcome { return outcome }),
		ModelName: scenarioDecisionModelName,
	}
}

func (decisionModel *scenarioDecisionModel) decidedTurnReadingTheScript() (intaketest.Outcome, bool) {
	if decisionModel.turnScript != nil && decisionModel.turnScript.pendingCount() > 0 {
		decisionModel.decideNextScriptedTurn()
	}
	return decisionModel.decidedTurn()
}

func (decisionModel *scenarioDecisionModel) decideNextScriptedTurn() {
	turnDocument, errorValue := decisionModel.turnScript.next()
	if errorValue != nil {
		return
	}
	var turnDecision turnclassification.TurnDecision
	if json.Unmarshal([]byte(strings.TrimSpace(turnDocument)), &turnDecision) != nil {
		return
	}
	decisionModel.rememberDecidedTurn(intaketest.Outcome{TurnDecision: turnDecision})
}

func (decisionModel *scenarioDecisionModel) decidedTurn() (intaketest.Outcome, bool) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	return decisionModel.decidedOutcome, decisionModel.hasDecidedTurn
}

func (decisionModel *scenarioDecisionModel) rememberDecidedTurn(outcome intaketest.Outcome) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	decisionModel.decidedOutcome = outcome
	decisionModel.hasDecidedTurn = true
	decisionModel.decidedTurnNumber = decisionModel.turnScript.currentTurnIndex()
}

func (decisionModel *scenarioDecisionModel) gatewayOutcome(request model.DecisionRequest) gatewaytest.Outcome {
	if !decisionModel.isAddressingScript && isDirectPlacement(request) {
		return gatewaytest.Outcome{Addressing: scenarioDirectRequest, BusyRoute: inboundengagement.BusyRouteNewTask}
	}
	return gatewaytest.Outcome{Addressing: decisionModel.addressing, BusyRoute: inboundengagement.BusyRouteNewTask}
}

var scenarioDirectRequest = inboundengagement.AddressingDecision{Target: inboundengagement.AddressingTargetBot, ShouldRespond: true, Work: agentcontract.WorkEasy}

func isDirectPlacement(request model.DecisionRequest) bool {
	document, errorValue := json.Marshal(request.State)
	if errorValue != nil {
		return false
	}
	var state struct {
		Placement string `json:"placement"`
	}
	return json.Unmarshal(document, &state) == nil && state.Placement == "direct"
}

func scenarioAddressingDecision(addressingResponse string) inboundengagement.AddressingDecision {
	document := strings.TrimSpace(addressingResponse)
	if document == "" {
		document = scenarioIgnoringAddressingResponse
	}
	var decision inboundengagement.AddressingDecision
	if errorValue := json.Unmarshal([]byte(document), &decision); errorValue != nil {
		return inboundengagement.AddressingDecision{}
	}
	return decision
}

type scenarioReplyReader struct {
	decisionModel *scenarioDecisionModel
}

func (reader scenarioReplyReader) Read(_ context.Context, question approvalreply.Question, _ string, _ agentcontract.LLMCallObserver) (approvalreply.Reading, error) {
	if reader.decisionModel == nil {
		return approvalreply.Reading{}, nil
	}
	outcome, isDecided := reader.decisionModel.decidedTurnReadingTheScript()
	if !isDecided {
		return approvalreply.Reading{}, nil
	}
	return scriptedReading(question.Options, outcome.TurnDecision), nil
}

func scriptedReading(options []approvalreply.Option, turnDecision turnclassification.TurnDecision) approvalreply.Reading {
	for _, option := range options {
		if !option.IsDeclining && isScriptedOption(option, turnDecision) {
			return approvalreply.Reading{OptionID: option.ID}
		}
	}
	return approvalreply.Reading{}
}

func isScriptedOption(option approvalreply.Option, turnDecision turnclassification.TurnDecision) bool {
	if len(turnDecision.Choices) > 0 {
		return option.ID == turnDecision.Choices[0] || strings.HasSuffix(option.ID, ":"+turnDecision.Choices[0])
	}
	isRejecting := option.Meaning == approvalreply.RejectMeaning
	if turnDecision.Approval == nil {
		return false
	}
	return isRejecting == (*turnDecision.Approval == agentcontract.ApprovalSignalReject)
}

type splitDecisionModel struct {
	planning model.DecisionModel
	loop     model.DecisionModel
}

func scenarioHarnessDecisionModel(scenario VirtualSessionScenario, planning model.DecisionModel, loop model.DecisionModel) model.DecisionModel {
	if scenario.DecisionModel != nil {
		return planning
	}
	return splitDecisionModel{planning: planning, loop: loop}
}

func (decisionModel splitDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if asksPlanningQuestions(request.Questions) {
		return decisionModel.planning.Decide(ctx, request)
	}
	if decisionModel.loop == nil {
		return model.DecisionResponse{}, errors.New("decision model is not configured")
	}
	return decisionModel.loop.Decide(ctx, request)
}

func asksPlanningQuestions(questions map[string]model.DecisionQuestion) bool {
	for questionName := range questions {
		if strings.Contains(questionName, ".") {
			return true
		}
	}
	return false
}
