//go:build !nobundledharness

package connectors

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/agenttest"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/defaultharness"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessdriver"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessselection"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/blueclaw/internal/reply"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const stopRequestPrompt = "그만해"

const slowToolName = "slow_lookup"

const promptCancellationLimit = 2 * time.Second

type blockedCall struct {
	started     chan struct{}
	cancelled   chan struct{}
	released    chan struct{}
	startOnce   sync.Once
	endOnce     sync.Once
	releaseOnce sync.Once
}

func (call *blockedCall) release() {
	call.releaseOnce.Do(func() { close(call.released) })
}

func newBlockedCall() *blockedCall {
	return &blockedCall{started: make(chan struct{}), cancelled: make(chan struct{}), released: make(chan struct{})}
}

func (call *blockedCall) blockUntilCancelled(ctx context.Context) error {
	call.startOnce.Do(func() { close(call.started) })
	select {
	case <-ctx.Done():
		call.endOnce.Do(func() { close(call.cancelled) })
		return ctx.Err()
	case <-call.released:
		return context.DeadlineExceeded
	}
}

type blockingCapabilityService struct {
	call        *blockedCall
	invocations atomic.Int32
}

func (service *blockingCapabilityService) client() capability.Client {
	return capability.Client{Endpoint: "http://capability.test", HTTPClient: testHTTPDoer(service.answer)}
}

func (service *blockingCapabilityService) answer(request *http.Request) (*http.Response, error) {
	if request.URL.Path == "/v1/capabilities" {
		return testCapabilityRegistrySelfHealResponse(), nil
	}
	service.invocations.Add(1)
	return nil, service.call.blockUntilCancelled(request.Context())
}

type blockingActionModel struct {
	*agenttest.ScriptedLanguageModel
	blockedActionNumber int
	call                *blockedCall
	actionCalls         atomic.Int32
}

func (languageModel *blockingActionModel) TextChatCompleter() (llm.ChatCompleter, bool) {
	return blockingChatCompleter{languageModel: languageModel}, true
}

type blockingChatCompleter struct {
	languageModel *blockingActionModel
}

func (completer blockingChatCompleter) GenerateChatCompletion(ctx context.Context, request llm.ChatCompletionRequest) (llm.ChatCompletionResponse, error) {
	languageModel := completer.languageModel
	if request.SchemaName == "bluecollar_agent_turn_action" && int(languageModel.actionCalls.Add(1)) == languageModel.blockedActionNumber {
		return llm.ChatCompletionResponse{}, languageModel.call.blockUntilCancelled(ctx)
	}
	return languageModel.ScriptedLanguageModel.ChatCompleter().GenerateChatCompletion(ctx, request)
}

func slowToolCallAction() string {
	return `{"action":"continue","toolName":"` + slowToolName + `","toolInput":{},"nextStepPlan":{"objective":"look the answer up","expectedTools":[],"expectedNextResults":["the lookup answers"],"doneCriteria":["the lookup answered"],"risk":"the lookup may be slow","workingSetReason":"the lookup is required"}}`
}

type stopWhileRunningFixture struct {
	connectorRuntime *ConnectorRuntime
	adapter          *testAdapter
	queue            *testConnectorQueueRepository
	languageModel    *blockingActionModel
	capability       *blockingCapabilityService
	call             *blockedCall
	gatewayDecider   *scriptedGatewayDecider
	heldDecision     *heldDecision
}

type runningTaskScript struct {
	blockedActionNumber int
	actions             []string
	relatesToActiveTask bool
	heldDecisionNumber  int
}

type heldDecision struct {
	number  int32
	calls   atomic.Int32
	reached chan struct{}
	release chan struct{}
}

type holdingGatewayDecider struct {
	*scriptedGatewayDecider
	held *heldDecision
}

func (decider holdingGatewayDecider) Decide(ctx context.Context, facts inboundengagement.Facts, observe agentcontract.LLMCallObserver) ([]inboundengagement.Judgment, error) {
	if decider.held.calls.Add(1) == decider.held.number {
		close(decider.held.reached)
		select {
		case <-decider.held.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return decider.scriptedGatewayDecider.Decide(ctx, facts, observe)
}

func gatewayDeciderFor(script runningTaskScript, decider *scriptedGatewayDecider) (inboundengagement.Decider, *heldDecision) {
	if script.heldDecisionNumber == 0 {
		return decider, nil
	}
	held := &heldDecision{number: int32(script.heldDecisionNumber), reached: make(chan struct{}), release: make(chan struct{})}
	return holdingGatewayDecider{scriptedGatewayDecider: decider, held: held}, held
}

func toolBlockedScript() runningTaskScript {
	return runningTaskScript{actions: []string{slowToolCallAction(), slowToolCallAction(), connectorNoToolFallbackFinishMessage("끝났습니다")}, relatesToActiveTask: true}
}

func modelBlockedScript() runningTaskScript {
	return runningTaskScript{blockedActionNumber: 1, actions: []string{slowToolCallAction(), connectorNoToolFallbackFinishMessage("끝났습니다")}, relatesToActiveTask: true}
}

func newStopWhileRunningFixture(t *testing.T, script runningTaskScript) *stopWhileRunningFixture {
	t.Helper()
	call := newBlockedCall()
	blockedActionNumber, actions := script.blockedActionNumber, script.actions
	languageModel := &blockingActionModel{
		ScriptedLanguageModel: agenttest.NewScriptedLanguageModel(agenttest.ScriptedLanguageModelOptions{
			ActionResponses: actions,
			ChatResponsesBySchema: map[string][]string{
				"blueclaw_reply": {"진행 중이던 작업을 멈췄습니다."},
			},
			DefaultResponsesBySchema: map[string]string{
				"bluecollar_turn_router": `{"route":"start_task","classification":"bounded_task","taskShape":"research_task","level":"low","requestedOutputFormats":null,"responseLanguage":"ko","reason":"scripted test default","userFacingReply":""}`,
			},
		}),
		blockedActionNumber: blockedActionNumber,
		call:                call,
	}
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	gatewayDecider := &scriptedGatewayDecider{addressing: addressedToBot(), relatesToActiveTask: script.relatesToActiveTask, stopPrompt: stopRequestPrompt}
	decider, held := gatewayDeciderFor(script, gatewayDecider)
	connectorRuntime, adapter := connectorRuntimeForHarness(t, bundledACPHarness(t, taskRunService, languageModel), decider, reply.NewGenerator(languageModel, nil), taskRunService, languageModel)
	t.Cleanup(call.release)
	connectorRuntime.UseAllowedToolNames([]string{"conversation_history", slowToolName})
	service := &blockingCapabilityService{call: call}
	connectorRuntime.UseTestCapabilityTools(service.client(), []string{slowToolName})
	queue := &testConnectorQueueRepository{}
	connectorRuntime.UseEventRepository(queue)
	return &stopWhileRunningFixture{connectorRuntime: connectorRuntime, adapter: adapter, queue: queue, languageModel: languageModel, capability: service, call: call, gatewayDecider: gatewayDecider, heldDecision: held}
}

func bundledACPHarness(t *testing.T, taskRunService *task.TaskRunService, languageModel llm.LanguageModelProvider) agentcontract.Harness {
	t.Helper()
	tokenCount := atomic.Int64{}
	resolver := mcpserver.NewSessionTokenRequesterResolver(func() string { return "session-" + strconv.FormatInt(tokenCount.Add(1), 10) })
	server := httptest.NewServer(mcpserver.NewToolCatalogHandler(resolver, "test"))
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	factory, errorValue := harnessselection.Select(
		config.HarnessConfiguration{Name: harnessselection.BundledACPHarnessName},
		harnessselection.ToolCatalogEndpoint{URL: server.URL, Resolver: resolver},
		harnessselection.SandboxProcessBoundary{},
		harnessselection.WithBundledACPFactory(defaultharness.NewFactory),
	)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	harness, _ := factory(harnessdriver.Dependencies{
		TaskRunStore:                taskRunService,
		TaskTierLanguageModels:      agentcontract.TaskTierLanguageModels{XLow: languageModel, Low: languageModel, Medium: languageModel, High: languageModel, XHigh: languageModel, Max: languageModel},
		IntakeLanguageModelProvider: languageModel,
		DecisionModel:               &intaketest.LanguageModelDecisionModel{LanguageModel: languageModel},
	})
	return harness
}

func (fixture *stopWhileRunningFixture) send(t *testing.T, event PlatformInboundEvent) {
	t.Helper()
	if _, errorValue := fixture.connectorRuntime.HandleInboundEvent(context.Background(), fixture.adapter, event); errorValue != nil {
		t.Fatalf("the message could not be queued: %v", errorValue)
	}
}

func (fixture *stopWhileRunningFixture) startTheRequestInTheBackground(t *testing.T, event PlatformInboundEvent) <-chan struct{} {
	t.Helper()
	fixture.send(t, event)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		fixture.connectorRuntime.processNextQueuedConnectorEvent(context.Background())
	}()
	select {
	case <-fixture.call.started:
	case <-finished:
		t.Fatal("the request finished before its blocked call started")
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the blocked call never started")
	}
	return finished
}

func (fixture *stopWhileRunningFixture) deliverAProgressNote(t *testing.T, request PlatformInboundEvent, runningTask task.TaskRun) {
	t.Helper()
	request.Platform = fixture.adapter.Name()
	replyTarget := ReplyTarget{ConversationID: request.ConversationID, ReplyTargetID: request.ReplyTargetID}
	note := OutboundReply{Message: "터미널을 여는 중입니다.", TaskRunID: runningTask.TaskRunID, ReplyKind: connectorReplyKindCheckpoint}
	if _, errorValue := fixture.connectorRuntime.enqueueConnectorReply(withConnectorEvent(context.Background(), request), replyTarget, note); errorValue != nil {
		t.Fatalf("the progress note could not be queued: %v", errorValue)
	}
	if !fixture.connectorRuntime.processNextQueuedConnectorReply(context.Background()) {
		t.Fatal("the outbox delivered nothing")
	}
}

func (fixture *stopWhileRunningFixture) runningTask(t *testing.T) task.TaskRun {
	t.Helper()
	for _, taskRun := range fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1") {
		if taskRun.Status == task.TaskStatusRunning {
			return taskRun
		}
	}
	t.Fatalf("no task is running, runs: %+v", fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1"))
	return task.TaskRun{}
}

func stopRequestEvent() PlatformInboundEvent {
	event := testInboundEvent("message-stop-request")
	event.Prompt = stopRequestPrompt
	event.RawReceivedAt = time.Now()
	return event
}

func longRequestEvent() PlatformInboundEvent {
	event := testInboundEvent("message-long-request")
	event.Prompt = "터미널로 새 창 띄워서 만들면 되잖아."
	event.RawReceivedAt = time.Now()
	return event
}

func (fixture *stopWhileRunningFixture) queueHoldsAReplyFor(taskRunID string, message string) bool {
	fixture.queue.mutex.Lock()
	defer fixture.queue.mutex.Unlock()
	for _, queuedReply := range fixture.queue.pendingReplies {
		if queuedReply.Reply.TaskRunID == taskRunID && queuedReply.Reply.Message == message {
			return true
		}
	}
	return false
}

func (fixture *stopWhileRunningFixture) queueHoldsTheRequestsOwnReply(taskRunID string) bool {
	fixture.queue.mutex.Lock()
	defer fixture.queue.mutex.Unlock()
	for _, queuedReply := range fixture.queue.pendingReplies {
		if queuedReply.Reply.TaskRunID == taskRunID && queuedReply.RawEventID == longRequestEvent().DedupeKey() && queuedReply.Reply.ReplyKind != connectorReplyKindCheckpoint {
			return true
		}
	}
	return false
}

func ledgerNames(connectorRuntime *ConnectorRuntime, taskRunID string) string {
	names := []string{}
	for _, taskEvent := range connectorRuntime.taskRunService.ListTaskEvent(taskRunID) {
		names = append(names, taskEvent.Name)
	}
	return strings.Join(names, ", ")
}

func (fixture *stopWhileRunningFixture) settle(t *testing.T, event PlatformInboundEvent) <-chan struct{} {
	t.Helper()
	fixture.send(t, event)
	return fixture.processTheNextMessage()
}

func (fixture *stopWhileRunningFixture) releasedCount() int {
	fixture.queue.mutex.Lock()
	defer fixture.queue.mutex.Unlock()
	return len(fixture.queue.releasedEvents)
}

func (fixture *stopWhileRunningFixture) startTheAnsweredRequest(t *testing.T) (task.TaskRun, <-chan struct{}) {
	t.Helper()
	request := longRequestEvent()
	requestFinished := fixture.startTheRequestInTheBackground(t, request)
	runningTask := fixture.runningTask(t)
	fixture.deliverAProgressNote(t, request, runningTask)
	return runningTask, requestFinished
}

type startRequest func(*stopWhileRunningFixture, *testing.T) (task.TaskRun, <-chan struct{})

func requestShapes() map[string]startRequest {
	return map[string]startRequest{
		"after a progress note": (*stopWhileRunningFixture).startTheAnsweredRequest,
		"before any reply":      (*stopWhileRunningFixture).startTheUnansweredRequest,
	}
}

func (fixture *stopWhileRunningFixture) startTheUnansweredRequest(t *testing.T) (task.TaskRun, <-chan struct{}) {
	t.Helper()
	requestFinished := fixture.startTheRequestInTheBackground(t, longRequestEvent())
	return fixture.runningTask(t), requestFinished
}

func eachRequestShape(t *testing.T, test func(*testing.T, startRequest)) {
	for shapeName, start := range requestShapes() {
		t.Run(shapeName, func(t *testing.T) { test(t, start) })
	}
}

func atRoot(event PlatformInboundEvent) PlatformInboundEvent {
	isThread := false
	event.ReplyTargetID = event.MessageID
	event.IsThread = &isThread
	return event
}

func TestMessagesSentBeforeTheRunStartsAreReadAsOneRequest(t *testing.T) {
	fixture := newStopWhileRunningFixture(t, toolBlockedScript())
	fixture.send(t, longRequestEvent())
	fixture.send(t, correctionEvent("message-correction", "PDF 말고 HTML로"))

	fixture.processTheNextMessage()

	fixture.assertOneRunReadBoth(t)
}

func TestAMessageSentWhileTheRequestIsDecidedIsReadWithIt(t *testing.T) {
	script := toolBlockedScript()
	script.heldDecisionNumber = 1
	fixture := newStopWhileRunningFixture(t, script)
	fixture.send(t, longRequestEvent())
	firstSettled := fixture.processTheNextMessage()
	awaitHeldDecision(t, fixture.heldDecision)

	fixture.send(t, correctionEvent("message-correction", "PDF 말고 HTML로"))
	awaitSettled(t, firstSettled)
	fixture.processTheNextMessage()

	fixture.assertOneRunReadBoth(t)
}

func correctionEvent(messageID string, prompt string) PlatformInboundEvent {
	event := testInboundEvent(messageID)
	event.Prompt = prompt
	event.RawReceivedAt = time.Now()
	return event
}

func (decider *scriptedGatewayDecider) failWith(errorValue error) {
	decider.mutex.Lock()
	defer decider.mutex.Unlock()
	decider.errorValue = errorValue
}

func awaitHeldDecision(t *testing.T, held *heldDecision) {
	t.Helper()
	select {
	case <-held.reached:
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the decision to hold was never asked")
	}
}

func (fixture *stopWhileRunningFixture) processTheNextMessage() <-chan struct{} {
	settled := make(chan struct{})
	go func() {
		defer close(settled)
		fixture.connectorRuntime.processNextQueuedConnectorEvent(context.Background())
	}()
	return settled
}

func (fixture *stopWhileRunningFixture) letTheRunFinish(t *testing.T, requestFinished <-chan struct{}) {
	t.Helper()
	fixture.call.release()
	select {
	case <-requestFinished:
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the running task never finished on its own")
	}
}

func (fixture *stopWhileRunningFixture) drainTheInbox(t *testing.T) {
	t.Helper()
	for attempt := 0; fixture.connectorRuntime.processNextQueuedConnectorEvent(context.Background()); attempt++ {
		if attempt > 10 {
			t.Fatal("the inbox never drained")
		}
	}
}

func (fixture *stopWhileRunningFixture) assertOneRunReadBoth(t *testing.T) {
	t.Helper()
	select {
	case <-fixture.call.started:
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the request read together never ran")
	}
	runs := fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1")
	if len(runs) != 1 {
		t.Fatalf("messages sent before the run started ran apart: %+v", runs)
	}
	for _, prompt := range []string{longRequestEvent().Prompt, "PDF 말고 HTML로"} {
		if !strings.Contains(runs[0].Prompt, prompt) {
			t.Fatalf("the one run did not read %q: %q", prompt, runs[0].Prompt)
		}
	}
}

func awaitSettled(t *testing.T, settled <-chan struct{}) {
	t.Helper()
	select {
	case <-settled:
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the message was never settled")
	}
}

func assertTheTaskIsStillRunning(t *testing.T, fixture *stopWhileRunningFixture, runningTask task.TaskRun) {
	t.Helper()
	currentTask, _ := fixture.connectorRuntime.taskRunService.FindTaskRun(runningTask.TaskRunID)
	if currentTask.Status != task.TaskStatusRunning {
		t.Fatalf("the running task was disturbed, status %q; ledger: %s", currentTask.Status, ledgerNames(fixture.connectorRuntime, runningTask.TaskRunID))
	}
	select {
	case <-fixture.call.cancelled:
		t.Fatal("the running task's call in flight was cancelled")
	default:
	}
}

func (fixture *stopWhileRunningFixture) assertTheRunReadEverything(t *testing.T, runningTask task.TaskRun, messageIDs ...string) {
	t.Helper()
	for _, messageID := range messageIDs {
		if !fixture.connectorRuntime.wasReadByTheTask(runningTask.TaskRunID, messageID) {
			t.Fatalf("the run ended without reading %s: %s", messageID, ledgerNames(fixture.connectorRuntime, runningTask.TaskRunID))
		}
	}
	if runs := fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1"); len(runs) != 1 || runs[0].Status != task.TaskStatusCompleted {
		t.Fatalf("the thread has to have one run, ended by its own answer: %+v", runs)
	}
	if !fixture.queueHoldsTheRequestsOwnReply(runningTask.TaskRunID) {
		t.Fatalf("the run answered nobody, replies: %+v", fixture.queue.pendingReplies)
	}
}

func (fixture *stopWhileRunningFixture) awaitWritten(t *testing.T, runningTask task.TaskRun, messageID string) {
	t.Helper()
	deadline := agenttest.WhenTheTestRunsOut(t)
	for !fixture.connectorRuntime.wasWrittenIntoTheTurn(runningTask.TaskRunID, messageID) {
		select {
		case <-deadline:
			t.Fatalf("%s never reached the running task: %s", messageID, ledgerNames(fixture.connectorRuntime, runningTask.TaskRunID))
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestAMessageSentWhileAToolRunsIsReadByTheSameRunOnceTheToolReturns(t *testing.T) {
	eachRequestShape(t, func(t *testing.T, start startRequest) {
		fixture := newStopWhileRunningFixture(t, toolBlockedScript())
		runningTask, requestFinished := start(fixture, t)
		settled := fixture.settle(t, correctionEvent("message-correction", "PDF 말고 HTML로"))
		fixture.awaitWritten(t, runningTask, "message-correction")
		assertTheTaskIsStillRunning(t, fixture, runningTask)

		fixture.letTheRunFinish(t, requestFinished)

		awaitSettled(t, settled)
		fixture.assertTheRunReadEverything(t, runningTask, "message-correction")
	})
}

func TestAMessageSentWhileTheModelThinksCutsTheThoughtShort(t *testing.T) {
	eachRequestShape(t, func(t *testing.T, start startRequest) {
		fixture := newStopWhileRunningFixture(t, modelBlockedScript())
		runningTask, requestFinished := start(fixture, t)

		settled := fixture.settle(t, correctionEvent("message-correction", "PDF 말고 HTML로"))

		select {
		case <-fixture.call.cancelled:
		case <-agenttest.WhenTheTestRunsOut(t):
			t.Fatalf("the model kept thinking about the request as it was: %s", ledgerNames(fixture.connectorRuntime, runningTask.TaskRunID))
		}
		fixture.letTheRunFinish(t, requestFinished)
		awaitSettled(t, settled)
		fixture.assertTheRunReadEverything(t, runningTask, "message-correction")
	})
}

func TestTwoMessagesSentBackToBackAreBothReadByTheRunningTask(t *testing.T) {
	fixture := newStopWhileRunningFixture(t, toolBlockedScript())
	runningTask, requestFinished := fixture.startTheUnansweredRequest(t)
	firstSettled := fixture.settle(t, correctionEvent("message-first-correction", "HTML로 해줘"))
	fixture.awaitWritten(t, runningTask, "message-first-correction")
	secondSettled := fixture.settle(t, correctionEvent("message-second-correction", "제목도 바꿔줘"))
	fixture.awaitWritten(t, runningTask, "message-second-correction")

	fixture.letTheRunFinish(t, requestFinished)

	awaitSettled(t, firstSettled)
	awaitSettled(t, secondSettled)
	fixture.assertTheRunReadEverything(t, runningTask, "message-first-correction", "message-second-correction")
}

func TestAWordToStopEndsTheWorkWithoutWaitingForItsToolOrThought(t *testing.T) {
	for scriptName, script := range map[string]runningTaskScript{"a tool runs": toolBlockedScript(), "the model thinks": modelBlockedScript()} {
		t.Run(scriptName, func(t *testing.T) {
			fixture := newStopWhileRunningFixture(t, script)
			runningTask, requestFinished := fixture.startTheUnansweredRequest(t)

			settled := fixture.settle(t, stopRequestEvent())

			awaitSettled(t, requestFinished)
			awaitSettled(t, settled)
			fixture.assertTheRunWasStopped(t, runningTask, "message-stop-request")
		})
	}
}

func TestAStopEndsWhatWasAskedBeforeItToo(t *testing.T) {
	fixture := newStopWhileRunningFixture(t, toolBlockedScript())
	runningTask, requestFinished := fixture.startTheUnansweredRequest(t)
	correctionSettled := fixture.settle(t, correctionEvent("message-correction", "HTML로 해줘"))
	fixture.awaitWritten(t, runningTask, "message-correction")

	stopSettled := fixture.settle(t, stopRequestEvent())

	awaitSettled(t, requestFinished)
	awaitSettled(t, correctionSettled)
	awaitSettled(t, stopSettled)
	fixture.assertTheRunWasStopped(t, runningTask, "message-correction", "message-stop-request")
}

func (fixture *stopWhileRunningFixture) assertTheRunWasStopped(t *testing.T, stoppedTask task.TaskRun, messageIDs ...string) {
	t.Helper()
	runs := fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1")
	if len(runs) != 1 || runs[0].Status != task.TaskStatusCancelled || runs[0].FailureReason != task.CancelReasonStoppedInItsThread {
		t.Fatalf("the thread has to have one run, stopped in its thread: %+v", runs)
	}
	if asking := fixture.messagesThatAskedToStop(stoppedTask.TaskRunID); !slices.Equal(asking, []string{"message-stop-request"}) {
		t.Fatalf("the ledger says %q stopped the work", asking)
	}
	for _, messageID := range messageIDs {
		if !fixture.connectorRuntime.wasReadByTheTask(stoppedTask.TaskRunID, messageID) {
			t.Fatalf("the stop left %s waiting: %s", messageID, ledgerNames(fixture.connectorRuntime, stoppedTask.TaskRunID))
		}
	}
	if !fixture.queueHoldsAReplyFor(stoppedTask.TaskRunID, stoppedReplyFor("ko")) && !fixture.queueHoldsAReplyFor(stoppedTask.TaskRunID, stoppedReplyFor("en")) {
		t.Fatalf("nobody was told the work stopped, replies: %+v", fixture.queue.pendingReplies)
	}
}

func (fixture *stopWhileRunningFixture) messagesThatAskedToStop(taskRunID string) []string {
	messageIDs := []string{}
	for _, taskEvent := range fixture.connectorRuntime.taskRunService.ListTaskEvent(taskRunID) {
		if taskEvent.Name == agentcontract.TaskEventTaskStopRequested {
			messageIDs = append(messageIDs, messageNamedBy(taskEvent))
		}
	}
	return messageIDs
}
