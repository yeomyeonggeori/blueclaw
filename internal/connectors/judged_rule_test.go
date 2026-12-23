//go:build !nobundledharness

package connectors

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalreply"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement/gatewaytest"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/memory/memorytest"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract/harnesstest"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const contractAmountText = "A사 계약 금액은 37억 원으로 확정됐어요. 정리해줘"

const contractAmountFigure = "37억"

var contractAmountRule = inboundengagement.JudgedRule{Name: "계약 금액", Description: "미공개 계약 금액", Action: inboundengagement.JudgedRuleActionBlock}

var customerNameRule = inboundengagement.JudgedRule{Name: "고객사 이름", Description: "계약 전 고객사의 이름", Action: inboundengagement.JudgedRuleActionLog}

type ruleJudgingDecisionModel struct {
	mutex    sync.Mutex
	outcome  gatewaytest.Outcome
	requests []model.DecisionRequest
}

func (decisionModel *ruleJudgingDecisionModel) Decide(_ context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	decisionModel.requests = append(decisionModel.requests, request)
	return model.DecisionResponse{Answers: gatewaytest.Answers(request.Questions, decisionModel.outcome)}, nil
}

func (decisionModel *ruleJudgingDecisionModel) answer(outcome gatewaytest.Outcome) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	decisionModel.outcome = outcome
}

func (decisionModel *ruleJudgingDecisionModel) requestsSince(index int) string {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	document, _ := json.Marshal(decisionModel.requests[index:])
	return string(document)
}

func (decisionModel *ruleJudgingDecisionModel) requestCount() int {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	return len(decisionModel.requests)
}

type recordingNoticeModel struct {
	testLanguageModel
	mutex    sync.Mutex
	requests []llm.ChatCompletionRequest
}

func (noticeModel *recordingNoticeModel) GenerateRecoveryChatCompletion(ctx context.Context, request llm.ChatCompletionRequest) (llm.ChatCompletionResponse, error) {
	noticeModel.mutex.Lock()
	noticeModel.requests = append(noticeModel.requests, request)
	noticeModel.mutex.Unlock()
	return noticeModel.testLanguageModel.GenerateRecoveryChatCompletion(ctx, request)
}

func (noticeModel *recordingNoticeModel) everyPrompt() string {
	noticeModel.mutex.Lock()
	defer noticeModel.mutex.Unlock()
	document, _ := json.Marshal(noticeModel.requests)
	return string(document)
}

type lockedBuilder struct {
	mutex   sync.Mutex
	builder strings.Builder
}

func (logs *lockedBuilder) Write(document []byte) (int, error) {
	logs.mutex.Lock()
	defer logs.mutex.Unlock()
	return logs.builder.Write(document)
}

func (logs *lockedBuilder) String() string {
	logs.mutex.Lock()
	defer logs.mutex.Unlock()
	return logs.builder.String()
}

type judgedRuleFixture struct {
	connectorRuntime *ConnectorRuntime
	adapter          *testAdapter
	harness          *harnesstest.Harness
	decisionModel    *ruleJudgingDecisionModel
	noticeModel      *recordingNoticeModel
	logs             *lockedBuilder
}

func newJudgedRuleFixture(t *testing.T, rules []inboundengagement.JudgedRule, outcome gatewaytest.Outcome) *judgedRuleFixture {
	t.Helper()
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	harness := harnesstest.New(taskRunService)
	decisionModel := &ruleJudgingDecisionModel{outcome: outcome}
	connectorRuntime, adapter := connectorRuntimeForHarness(t, harness, inboundengagement.NewDecisionModelDecider(decisionModel, nil), harness, taskRunService, testLanguageModel{reply: "stub"})
	connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return rules })
	noticeModel := &recordingNoticeModel{testLanguageModel: testLanguageModel{reply: "회사 규칙 '계약 금액'에 걸려서 이 메시지는 처리하지 않았어요."}}
	connectorRuntime.UseNoticeLanguageModel(noticeModel)
	logs := &lockedBuilder{}
	connectorRuntime.logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return &judgedRuleFixture{connectorRuntime: connectorRuntime, adapter: adapter, harness: harness, decisionModel: decisionModel, noticeModel: noticeModel, logs: logs}
}

func (fixture *judgedRuleFixture) handle(t *testing.T, event PlatformInboundEvent) ConnectorRuntimeResult {
	t.Helper()
	result, errorValue := fixture.connectorRuntime.HandleInboundEvent(context.Background(), fixture.adapter, event)
	if errorValue != nil {
		t.Fatalf("the event failed: %v", errorValue)
	}
	return result
}

func directMessage(messageID string, prompt string) PlatformInboundEvent {
	event := testInboundEvent(messageID)
	event.Prompt = prompt
	return event
}

func firedOnTheFirstRule() gatewaytest.Outcome {
	return gatewaytest.Outcome{Addressing: addressedToBot(), FiredJudgedRules: []int{0}}
}

func TestAMessageABlockRuleFiresOnLaunchesNothingAndTheRequesterIsToldWhichRule(t *testing.T) {
	fixture := newJudgedRuleFixture(t, []inboundengagement.JudgedRule{contractAmountRule}, firedOnTheFirstRule())

	result := fixture.handle(t, directMessage("message-blocked", contractAmountText))

	if fixture.harness.RunTurnCallCount() != 0 {
		t.Fatalf("a blocked message launched %d turns", fixture.harness.RunTurnCallCount())
	}
	if !result.Ignored || result.Reason != inboundengagement.BlockedByCompanyRuleReason {
		t.Fatalf("expected the message withheld by the company rule, got %+v", result)
	}
	if len(fixture.adapter.sentReplies) != 1 || fixture.adapter.sentReplies[0].message != fixture.noticeModel.reply || fixture.adapter.sentReplies[0].failureNotice.Source != "generated" {
		t.Fatalf("expected the model's notice delivered once, got %+v", fixture.adapter.sentReplies)
	}
	if len(fixture.adapter.reactions) != 0 {
		t.Fatalf("a blocked message was reacted to: %+v", fixture.adapter.reactions)
	}
	notice := fixture.noticeModel.everyPrompt()
	if !strings.Contains(notice, contractAmountRule.Name) {
		t.Fatalf("the notice model was not told the rule by name: %s", notice)
	}
	if strings.Contains(notice, contractAmountFigure) {
		t.Fatalf("the notice model was handed the withheld message: %s", notice)
	}
}

func TestAWithheldMessageNeverReachesALaterTurnsModel(t *testing.T) {
	fixture := newJudgedRuleFixture(t, []inboundengagement.JudgedRule{contractAmountRule}, firedOnTheFirstRule())
	fixture.handle(t, directMessage("message-blocked", contractAmountText))
	fixture.decisionModel.answer(gatewaytest.Outcome{Addressing: addressedToBot()})
	requestsBefore := fixture.decisionModel.requestCount()
	later := directMessage("message-later", "아까 건 말고 지난주 회의록 정리해줘")
	later.Context.Messages = []VisibleContextMessage{
		{ID: "message-older", Speaker: "이샘플", Text: "지난주 회의 메모 올려둘게요"},
		{ID: "message-blocked", Speaker: "이샘플", Text: contractAmountText},
	}

	fixture.handle(t, later)

	if fixture.harness.RunTurnCallCount() != 1 {
		t.Fatalf("the later message launched %d turns, expected one", fixture.harness.RunTurnCallCount())
	}
	turnRequest, _ := json.Marshal(fixture.harness.LastTurnRequest())
	if strings.Contains(string(turnRequest), contractAmountFigure) {
		t.Fatalf("the later turn's model was handed the withheld message: %s", turnRequest)
	}
	if !strings.Contains(string(turnRequest), "지난주 회의 메모") {
		t.Fatalf("the later turn lost the rest of the conversation: %s", turnRequest)
	}
	if laterDecisions := fixture.decisionModel.requestsSince(requestsBefore); strings.Contains(laterDecisions, contractAmountFigure) {
		t.Fatalf("the later decision was handed the withheld message: %s", laterDecisions)
	}
}

func TestConversationHistoryLeavesAWithheldMessageOut(t *testing.T) {
	fixture := newJudgedRuleFixture(t, []inboundengagement.JudgedRule{contractAmountRule}, firedOnTheFirstRule())
	fixture.handle(t, directMessage("message-blocked", contractAmountText))
	fixture.adapter.historyContext = VisibleContext{Messages: []VisibleContextMessage{
		{ID: "message-older", Speaker: "이샘플", Text: "지난주 회의 메모 올려둘게요"},
		{ID: "message-blocked", Speaker: "이샘플", Text: contractAmountText},
	}, Materials: []InputAttachment{{FileID: "file-1", MessageID: "message-blocked", Filename: "계약서.pdf"}}}

	history, errorValue := connectorHistoryProvider{fetchHistory: fixture.connectorRuntime.historyFetcherFor(fixture.adapter)}.FetchHistory(context.Background(), "cursor", 20)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	document, _ := json.Marshal(history)
	if strings.Contains(string(document), contractAmountFigure) || strings.Contains(string(document), "계약서.pdf") {
		t.Fatalf("conversation history handed the model the withheld message: %s", document)
	}
	if len(history.Messages) != 1 {
		t.Fatalf("expected the older message to remain, got %+v", history.Messages)
	}
}

func TestALogRuleIsLoggedWithItsProbabilityAndTheTaskProceeds(t *testing.T) {
	fixture := newJudgedRuleFixture(t, []inboundengagement.JudgedRule{customerNameRule}, firedOnTheFirstRule())

	result := fixture.handle(t, directMessage("message-logged", contractAmountText))

	if fixture.harness.RunTurnCallCount() != 1 || result.Reason == inboundengagement.BlockedByCompanyRuleReason {
		t.Fatalf("a log rule stopped the message: %+v after %d turns", result, fixture.harness.RunTurnCallCount())
	}
	logs := fixture.logs.String()
	for _, expected := range []string{"connector.judged_rule.judged", "messageID=message-logged", "rule=\"고객사 이름\"", "action=log", "probability=1", "fired=true"} {
		if !strings.Contains(logs, expected) {
			t.Fatalf("expected the verdict log to carry %s, got %s", expected, logs)
		}
	}
	if strings.Contains(logs, contractAmountFigure) {
		t.Fatalf("the verdict log carried the message text: %s", logs)
	}
}

func TestAReplyToAParkedQuestionIsJudgedBeforeItIsReadAsAnAnswer(t *testing.T) {
	fixture := newThreadAskFixture(t, deleteApprovalScript())
	reader := &countingReplyReader{reading: approvalreply.Reading{OptionID: "approve"}}
	fixture.connectorRuntime.UseApprovalReplyReader(reader)
	fixture.connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return []inboundengagement.JudgedRule{contractAmountRule} })
	fixture.connectorRuntime.UseGatewayDecider(&scriptedGatewayDecider{addressing: addressedToBot(), judgedRules: []inboundengagement.JudgedRuleVerdict{{Rule: contractAmountRule, Probability: 0.9, IsFired: true}}})
	taskRun := parkedRunWithItsQuestionPosted(t, fixture)

	result := fixture.handle(t, threadReplyEvent("message-2", "네 진행해주세요. "+contractAmountText))

	if result.Reason != inboundengagement.BlockedByCompanyRuleReason || reader.readCount != 0 {
		t.Fatalf("the reply was read as an answer (%d readings) instead of withheld: %+v", reader.readCount, result)
	}
	if holds := fixture.holds(taskRun.TaskRunID); len(holds) != 1 || holds[0].State != holdrecord.StatePending {
		t.Fatalf("a withheld reply settled the question: %+v", holds)
	}
}

func TestASessionTurnABlockRuleFiresOnIsNotRememberedOrReactedTo(t *testing.T) {
	connectorRuntime, adapter, stores, decider := heardMemoryRuntime(t, memory.CircleScope("leadership"))
	connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return []inboundengagement.JudgedRule{contractAmountRule} })
	decider.judgedRules = []inboundengagement.JudgedRuleVerdict{{Rule: contractAmountRule, Probability: 0.9, IsFired: true}}
	event := roomEvent("chief@example.com", "director@example.com")
	event.Prompt = contractAmountText
	sessionTurn := connectorRuntime.OpenSessionTurn(context.Background(), event, "person-chief", adapter.SendReply)

	decision := sessionTurn.ResolveEngagement(context.Background())
	connectorRuntime.heardSettling.Wait()

	if decision.ShouldLaunch || decision.IgnoreReason != inboundengagement.BlockedByCompanyRuleReason {
		t.Fatalf("a blocked session message was acted on: %+v", decision)
	}
	if held := memorytest.Count(t, stores, memory.CircleScope("leadership")); held != 0 {
		t.Fatalf("a blocked message was remembered %d times", held)
	}
	if len(adapter.reactions) != 0 {
		t.Fatalf("a blocked message was reacted to: %+v", adapter.reactions)
	}
	if len(adapter.sentReplies) != 1 {
		t.Fatalf("expected one notice for the blocked message, got %+v", adapter.sentReplies)
	}
}

func TestASessionReplyToAParkedQuestionIsJudgedBeforeItIsReadAsAnAnswer(t *testing.T) {
	fixture := newThreadAskFixture(t, deleteApprovalScript())
	reader := &countingReplyReader{reading: approvalreply.Reading{OptionID: "approve"}}
	fixture.connectorRuntime.UseApprovalReplyReader(reader)
	fixture.connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return []inboundengagement.JudgedRule{contractAmountRule} })
	fixture.connectorRuntime.UseGatewayDecider(&scriptedGatewayDecider{addressing: addressedToBot(), judgedRules: []inboundengagement.JudgedRuleVerdict{{Rule: contractAmountRule, Probability: 0.9, IsFired: true}}})
	taskRun := parkedRunWithItsQuestionPosted(t, fixture)
	sessionTurn := fixture.connectorRuntime.OpenSessionTurn(context.Background(), threadReplyEvent("message-2", "네 진행해주세요. "+contractAmountText), "person-1", fixture.adapter.SendReply)

	answer := sessionTurn.AnswerParkedQuestion(context.Background())
	decision := sessionTurn.ResolveEngagement(context.Background())

	if answer.IsAnswer || reader.readCount != 0 {
		t.Fatalf("the reply was read as an answer (%d readings): %+v", reader.readCount, answer)
	}
	if decision.ShouldLaunch || decision.IgnoreReason != inboundengagement.BlockedByCompanyRuleReason {
		t.Fatalf("a withheld reply went on to launch: %+v", decision)
	}
	if holds := fixture.holds(taskRun.TaskRunID); len(holds) != 1 || holds[0].State != holdrecord.StatePending {
		t.Fatalf("a withheld reply settled the question: %+v", holds)
	}
	if notices := len(fixture.adapter.sentReplies); notices != 1 {
		t.Fatalf("expected one notice for the withheld reply, got %d", notices)
	}
}

type countingStopReader struct {
	readCount int
}

func (reader *countingStopReader) AsksToStop(context.Context, string, string, agentcontract.LLMCallObserver) (bool, error) {
	reader.readCount++
	return false, nil
}

func TestAMessageDuringTheWorkIsJudgedBeforeTheWorkOrAnyReaderSeesIt(t *testing.T) {
	fixture := newRunningTurnFixture(t, addressedToBot())
	fixture.decider.judgedRules = []inboundengagement.JudgedRuleVerdict{{Rule: contractAmountRule, Probability: 0.9, IsFired: true}}
	fixture.connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return []inboundengagement.JudgedRule{contractAmountRule} })
	reader := &countingStopReader{}
	fixture.connectorRuntime.UseStopRequestReader(reader)
	notices := []OutboundReply{}
	sessionTurn := fixture.connectorRuntime.OpenSessionTurn(context.Background(), directMessage("message-blocked", contractAmountText), "person-1", func(_ context.Context, _ ReplyTarget, notice OutboundReply) (string, error) {
		notices = append(notices, notice)
		return "dispatch-notice", nil
	})
	fixture.endTurn()

	isSettled, errorValue := sessionTurn.SettleBesideTheTurnInFlight(context.Background())

	if !isSettled || errorValue != nil {
		t.Fatalf("a withheld message was left for another turn: %v, %v", isSettled, errorValue)
	}
	if fixture.timesWritten() != 0 || reader.readCount != 0 {
		t.Fatalf("a withheld message reached the running work %d times and the stop reader %d times", fixture.timesWritten(), reader.readCount)
	}
	if len(notices) != 1 {
		t.Fatalf("expected one notice for the withheld message, got %+v", notices)
	}
}

func TestEveryMessageARevisedRequestCombinedIsWithheldTogether(t *testing.T) {
	fixture := newJudgedRuleFixture(t, []inboundengagement.JudgedRule{contractAmountRule}, firedOnTheFirstRule())
	combined := directMessage("message-correction", "아 그리고 오늘 안에 부탁해")
	combined.PreviousMessages = []PendingRequestMessage{{SourceReference: "test:direct-1:message-first", MessageID: "message-first", Prompt: contractAmountText}}

	fixture.handle(t, combined)

	withheld, errorValue := fixture.connectorRuntime.withheldMessages.WithheldMessageIDs(context.Background(), "test", []string{"message-first", "message-correction"})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(withheld) != 2 {
		t.Fatalf("expected both combined messages withheld, got %v", withheld)
	}
}
