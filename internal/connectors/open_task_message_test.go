//go:build !nobundledharness

package connectors

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/agenttest"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type runningTurnFixture struct {
	connectorRuntime *ConnectorRuntime
	decider          *scriptedGatewayDecider
	taskRunID        string
	endTurn          func()
}

func newRunningTurnFixture(t *testing.T, addressing inboundengagement.AddressingDecision) runningTurnFixture {
	t.Helper()
	connectorRuntime, _, _ := newStubbedTestConnectorRuntime(t)
	decider := &scriptedGatewayDecider{addressing: addressing}
	connectorRuntime.UseGatewayDecider(decider)
	taskRun := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1", ReplyTargetID: "reply-target-1"}, "보고서 작성")
	return runningTurnFixture{
		connectorRuntime: connectorRuntime,
		decider:          decider,
		taskRunID:        taskRun.TaskRunID,
		endTurn:          connectorRuntime.taskRunService.RegisterTaskRunCancel(taskRun.TaskRunID, func() {}),
	}
}

func (fixture runningTurnFixture) settle(event PlatformInboundEvent) <-chan bool {
	settled := make(chan bool, 1)
	sessionTurn := fixture.connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", nil)
	go func() {
		isSettled, _ := sessionTurn.SettleBesideTheTurnInFlight(context.Background())
		settled <- isSettled
	}()
	return settled
}

func (fixture runningTurnFixture) whenWritten(t *testing.T, act func()) {
	t.Helper()
	written := make(chan struct{}, 1)
	stopListening := fixture.connectorRuntime.taskRunService.RegisterTaskRunObserver(fixture.taskRunID, func(event task.RawTurnEvent) {
		if event.Name == agentcontract.TaskEventTaskSteerRequested {
			written <- struct{}{}
		}
	})
	defer stopListening()
	act()
	select {
	case <-written:
	case <-agenttest.WhenTheTestRunsOut(t):
		t.Fatal("the message never reached the running turn")
	}
}

func (fixture runningTurnFixture) read(messageID string) {
	fixture.connectorRuntime.taskRunService.AppendTaskEvent(fixture.taskRunID, agentcontract.TaskEventTaskSteerApplied, agentruntime.MarshalBody(map[string]string{"messageID": messageID}))
}

func (fixture runningTurnFixture) timesWritten() int {
	return taskEventCount(fixture.connectorRuntime, fixture.taskRunID, agentcontract.TaskEventTaskSteerRequested)
}

func taskEventCount(connectorRuntime *ConnectorRuntime, taskRunID string, eventName string) int {
	count := 0
	for _, taskEvent := range connectorRuntime.taskRunService.ListTaskEvent(taskRunID) {
		if taskEvent.Name == eventName {
			count++
		}
	}
	return count
}

func TestAMessageInTheThreadGoesToTheRunningTurnAndStartsNoOther(t *testing.T) {
	for _, words := range []string{"PDF 말고 HTML로 해 줘", "다 됐어?", "내일 일정도 알려줘"} {
		fixture := newRunningTurnFixture(t, addressedToBot())
		event := testInboundEvent("message-2")
		event.Prompt = words
		var settled <-chan bool
		fixture.whenWritten(t, func() { settled = fixture.settle(event) })
		fixture.read("message-2")
		fixture.endTurn()

		if !<-settled {
			t.Fatalf("%q was read by the running turn and still waits for another", words)
		}
		if runs := fixture.connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1"); len(runs) != 1 {
			t.Fatalf("%q started a second run in the thread: %+v", words, runs)
		}
	}
}

func TestADirectMessageIsInTheRunningTurnBeforeItIsJudged(t *testing.T) {
	fixture := newRunningTurnFixture(t, addressedToBot())
	held := &heldDecision{number: 1, reached: make(chan struct{}), release: make(chan struct{})}
	fixture.connectorRuntime.UseGatewayDecider(holdingGatewayDecider{scriptedGatewayDecider: fixture.decider, held: held})

	settled := fixture.settle(testInboundEvent("message-2"))
	awaitHeldDecision(t, held)

	if fixture.timesWritten() != 1 {
		t.Fatal("a message waited for its judgment before the running turn could read it")
	}
	close(held.release)
	fixture.endTurn()
	<-settled
}

func TestAMessageDuringTheWorkTakesOneJudgmentWhereverItIsWritten(t *testing.T) {
	for _, conversationType := range []string{"direct", "O"} {
		for _, rules := range [][]inboundengagement.JudgedRule{nil, {contractAmountRule}} {
			fixture := newRunningTurnFixture(t, addressedToBot())
			fixture.decider.stopPrompt = stopRequestPrompt
			fixture.connectorRuntime.UseJudgedRulesProvider(func() []inboundengagement.JudgedRule { return rules })
			event := testInboundEvent("message-2")
			event.Prompt = stopRequestPrompt
			event.Context.ConversationType = conversationType

			settled := fixture.settle(event)
			fixture.awaitStopped(t)
			fixture.endTurn()

			if !<-settled || fixture.decider.calls() != 1 {
				t.Errorf("a stop in a %s conversation with %d rules settled after %d judgments, expected one", conversationType, len(rules), fixture.decider.calls())
			}
		}
	}
}

func (fixture runningTurnFixture) awaitStopped(t *testing.T) {
	t.Helper()
	deadline := agenttest.WhenTheTestRunsOut(t)
	for !fixture.connectorRuntime.taskRunWasStoppedInItsThread(fixture.taskRunID) {
		select {
		case <-deadline:
			t.Fatalf("the work was never stopped: %s", ledgerNames(fixture.connectorRuntime, fixture.taskRunID))
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestAMessageLeftByTheRunningTurnIsNotJudgedAgainByTheNext(t *testing.T) {
	fixture := newRunningTurnFixture(t, inboundengagement.AddressingDecision{Target: inboundengagement.AddressingTargetHuman})
	event := testInboundEvent("message-2")
	event.Context.ConversationType = "O"
	if <-fixture.settle(event) {
		t.Fatal("words meant for a colleague were settled by the agent's work")
	}
	fixture.endTurn()

	decision := fixture.connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", nil).ResolveEngagement(context.Background())

	if decision.ShouldLaunch || fixture.decider.calls() != 1 {
		t.Fatalf("the message was judged %d times and launched=%v, expected its one judgment to stand", fixture.decider.calls(), decision.ShouldLaunch)
	}
}

func TestAMessageTheTurnEndedWithoutReadingIsLeftForTheNextTurn(t *testing.T) {
	fixture := newRunningTurnFixture(t, addressedToBot())
	var settled <-chan bool
	fixture.whenWritten(t, func() { settled = fixture.settle(testInboundEvent("message-2")) })

	fixture.endTurn()

	if <-settled {
		t.Fatal("a message nobody read counts as handled")
	}
}

func TestAMessageHandedOverTwiceIsWrittenOnce(t *testing.T) {
	fixture := newRunningTurnFixture(t, addressedToBot())
	var first <-chan bool
	fixture.whenWritten(t, func() { first = fixture.settle(testInboundEvent("message-2")) })
	fixture.connectorRuntime.writeIntoTheTurn(fixture.taskRunID, testInboundEvent("message-2"))
	fixture.read("message-2")
	isSettledAgain := <-fixture.settle(testInboundEvent("message-2"))
	fixture.endTurn()

	if !<-first || !isSettledAgain || fixture.timesWritten() != 1 {
		t.Fatalf("the turn was told %d times about one message, settled again=%v", fixture.timesWritten(), isSettledAgain)
	}
}

func TestWhatIsSpokenIntoARunningTurnSaysItMayBeMisheard(t *testing.T) {
	typed := testInboundEvent("message-2")
	spoken := testInboundEvent("message-3")
	spoken.Context.IsRequestTranscribed = true

	if steeringInstructionOf(typed) != textWithAttachments(typed) {
		t.Fatalf("typed words were handed over as %q", steeringInstructionOf(typed))
	}
	if steeringInstructionOf(spoken) != textWithAttachments(spoken)+"\n\n"+agentcontract.TranscribedRequestGuidance {
		t.Fatalf("spoken words were handed over as %q", steeringInstructionOf(spoken))
	}
}

func TestTheFirstMessageOfAnotherThreadLeavesTheRunningTurnAlone(t *testing.T) {
	fixture := newRunningTurnFixture(t, addressedToBot())

	isSettled := <-fixture.settle(PlatformInboundEvent(rootMessage("message-new", "message-new")))

	if isSettled || fixture.timesWritten() != 0 {
		t.Fatalf("a new thread spoke into the work of another: settled=%v written=%d", isSettled, fixture.timesWritten())
	}
}

func TestWhatIsSaidToAColleagueInARoomStaysOutOfTheRunningTurn(t *testing.T) {
	fixture := newRunningTurnFixture(t, inboundengagement.AddressingDecision{Target: inboundengagement.AddressingTargetHuman})
	event := testInboundEvent("message-2")
	event.Context.ConversationType = "O"

	isSettled := <-fixture.settle(event)

	if isSettled || fixture.timesWritten() != 0 {
		t.Fatalf("words meant for a colleague reached the agent's work: settled=%v written=%d", isSettled, fixture.timesWritten())
	}
}
