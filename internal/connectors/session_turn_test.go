//go:build !nobundledharness

package connectors

import (
	"context"
	"reflect"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract/harnesstest"
)

func TestASessionTurnLeavesARunWaitingOnApprovalToTheSessionThatAsked(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	harness := harnesstest.New(taskRunService)
	connectorRuntime, _ := connectorRuntimeForHarness(t, harness, harnessGateway(harness), harness, taskRunService, testLanguageModel{reply: "stub"})
	running := seedAbandonedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1"}, "박예시한테 DM 보내줘")
	if _, errorValue := connectorRuntime.taskRunService.PauseTaskRun(running.TaskRunID, task.TaskStatusWaitingApproval, "박예시에게 보낼까요?"); errorValue != nil {
		t.Fatal(errorValue)
	}
	event := testInboundEvent("message-yes")
	event.Prompt = "응 보내"
	isThread := false
	event.IsThread = &isThread
	sessionTurn := connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", func(context.Context, ReplyTarget, OutboundReply) (string, error) {
		t.Fatal("the session turn answered a message whose approval the session asks for itself")
		return "", nil
	})

	launchRequest, isAnswered, errorValue := sessionTurn.PrepareLaunch(context.Background(), agentruntime.TaskLaunchRequest{Prompt: event.Prompt})

	if errorValue != nil || isAnswered {
		t.Fatalf("the turn ended in settlement: answered=%v error=%v", isAnswered, errorValue)
	}
	if launchRequest.ExistingTaskRunID != "" {
		t.Fatalf("the message continued %q as an approval, which would carry out a call the session is still asking about", launchRequest.ExistingTaskRunID)
	}
}

func TestSessionTurnGatewayFactsMatchConnectorFactsAndScopeOpenTasks(t *testing.T) {
	connectorRuntime, adapter, _ := newStubbedTestConnectorRuntime(t)
	connectorRuntime.UseAgentIdentityProvider(func() agentcontract.AgentIdentity {
		return agentcontract.AgentIdentity{Name: "김인턴", Handle: "internkim"}
	})
	company := agentcontract.CompanyContext{Name: "주식회사 여명거리", TimeZone: "Asia/Seoul"}
	connectorRuntime.UseCompanyProvider(func() agentcontract.CompanyContext { return company })

	priorTask := connectorRuntime.taskRunService.CreateTaskRunWithOrigin("person-1", task.TaskRunOrigin{
		ConversationID: "direct-1",
		ReplyTargetID:  "thread-current",
		IsThread:       true,
	}, "이전 작업")
	if _, errorValue := connectorRuntime.taskRunService.CompleteTaskRun(priorTask.TaskRunID, "완료"); errorValue != nil {
		t.Fatal(errorValue)
	}
	seedWaitingQuestionInThread(t, connectorRuntime, "thread-current")
	event := threadReply("message-current", "thread-current")
	event.Context = VisibleContext{
		ConversationType: "direct",
		Messages:         []VisibleContextMessage{{Speaker: "이샘플", SpeakerHandle: "sample", Text: "이전 메시지"}},
		Sender: VisibleContextSender{
			Platform:    "test",
			SenderID:    "sender-user",
			Name:        "이샘플",
			CallingName: "샘플",
			Handle:      "sample",
		},
		InputAttachments: []InputAttachment{{Platform: "test", URL: "https://example.test/report.csv", Filename: "report.csv"}},
	}
	event.InputParts = []agentcontract.AgentPart{{
		Type: agentcontract.AgentPartTypeFile,
		File: &agentcontract.AgentFilePart{Filename: "report.csv", ContentType: "text/csv", SizeBytes: 42},
	}}

	sessionFacts := connectorRuntime.gatewayFactsForTurn(context.Background(), connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", nil).turn)
	connectorFacts := connectorRuntime.gatewayFactsForTurn(context.Background(), connectorRuntime.inboundTurnFor(context.Background(), adapter, event))

	if !reflect.DeepEqual(sessionFacts.AgentIdentity, connectorFacts.AgentIdentity) || sessionFacts.AgentIdentity.Name != "김인턴" || sessionFacts.AgentIdentity.Handle != "internkim" {
		t.Fatalf("the session facts lost the configured agent identity: %+v", sessionFacts.AgentIdentity)
	}
	if !reflect.DeepEqual(sessionFacts.Messages, connectorFacts.Messages) {
		t.Fatalf("the session facts differed from the connector's: session=%+v connector=%+v", sessionFacts.Messages, connectorFacts.Messages)
	}
	if sessionFacts.Messages[0].SenderName != "이샘플" || sessionFacts.Messages[0].SenderHandle != "sample" || len(sessionFacts.Messages[0].InputParts) != 1 || len(sessionFacts.Messages[0].Attachments) != 1 {
		t.Fatalf("the session facts lost sender or attachment facts: %+v", sessionFacts.Messages[0])
	}
	if !reflect.DeepEqual(sessionFacts.VisibleContext, event.Context.ToAgentVisibleContext()) || !reflect.DeepEqual(sessionFacts.Company, company) {
		t.Fatalf("the session facts lost the current context or company: context=%+v company=%+v", sessionFacts.VisibleContext, sessionFacts.Company)
	}
	if sessionFacts.OpenTask == nil || sessionFacts.OpenTask.PostedQuestion != "Set a Monday reminder to send it?" || sessionFacts.FinishedTask != nil {
		t.Fatalf("the session facts lost the waiting question: open=%+v finished=%+v", sessionFacts.OpenTask, sessionFacts.FinishedTask)
	}

	rootEvent := event
	isThread := false
	rootEvent.IsThread = &isThread
	rootEvent.ReplyTargetID = "message-root"
	rootFacts := connectorRuntime.gatewayFactsForTurn(context.Background(), connectorRuntime.OpenSessionTurn(context.Background(), rootEvent, "person-1", nil).turn)
	if rootFacts.OpenTask != nil || rootFacts.FinishedTask != nil {
		t.Fatalf("a root message inherited another thread's task: open=%+v finished=%+v", rootFacts.OpenTask, rootFacts.FinishedTask)
	}
	if !reflect.DeepEqual(rootFacts.Messages, sessionFacts.Messages) || !reflect.DeepEqual(rootFacts.VisibleContext, sessionFacts.VisibleContext) {
		t.Fatalf("changing thread scope changed the current message facts: messages=%+v context=%+v", rootFacts.Messages, rootFacts.VisibleContext)
	}
}

func TestASessionMessageThatStopsTheRunningTaskIsSettledWhileItRuns(t *testing.T) {
	connectorRuntime, _, harness := newStubbedTestConnectorRuntime(t)
	harness.BusyRoute = inboundengagement.BusyRouteCancel
	harness.IsActiveTaskFollowUp = true
	harness.Reply = "진행 중인 작업을 멈췄습니다."
	running := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1", ReplyTargetID: "reply-target-1"}, "메시지 앱 정리")
	event := testInboundEvent("message-stop-words")
	isRootMessage := false
	event.IsThread = &isRootMessage
	event.Prompt = "그만해"
	replies := []OutboundReply{}
	sessionTurn := connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", func(_ context.Context, _ ReplyTarget, reply OutboundReply) (string, error) {
		replies = append(replies, reply)
		return "dispatch-1", nil
	})

	isSettled, errorValue := sessionTurn.SettleBesideTheTurnInFlight(context.Background())

	if errorValue != nil || !isSettled {
		t.Fatalf("a stop said in words while the run works has to be settled then, not after the run: settled=%v error=%v", isSettled, errorValue)
	}
	if stopped, _ := connectorRuntime.taskRunService.FindTaskRun(running.TaskRunID); stopped.Status != task.TaskStatusCancelled {
		t.Fatalf("the running task has to stop, got %q", stopped.Status)
	}
	if len(replies) != 1 {
		t.Fatalf("the person is told once that it stopped, got %+v", replies)
	}
	if runs := connectorRuntime.taskRunService.ListTaskRunByPersonID("person-1"); len(runs) != 1 {
		t.Fatalf("a stop starts no task of its own, got %d runs", len(runs))
	}
}

func TestASessionMessageForOtherWorkWaitsForTheTurnInFlight(t *testing.T) {
	connectorRuntime, _, harness := newStubbedTestConnectorRuntime(t)
	harness.BusyRoute = inboundengagement.BusyRouteNewTask
	harness.IsActiveTaskFollowUp = true
	running := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1", ReplyTargetID: "reply-target-1"}, "메시지 앱 정리")
	event := testInboundEvent("message-other-work")
	isRootMessage := false
	event.IsThread = &isRootMessage
	event.Prompt = "내일 일정도 알려줘"
	sessionTurn := connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", func(context.Context, ReplyTarget, OutboundReply) (string, error) {
		t.Fatal("work that waits for the running task is not answered beside it")
		return "", nil
	})

	isSettled, errorValue := sessionTurn.SettleBesideTheTurnInFlight(context.Background())

	if errorValue != nil || isSettled {
		t.Fatalf("other work runs as its own turn once the running one ends: settled=%v error=%v", isSettled, errorValue)
	}
	if stillRunning, _ := connectorRuntime.taskRunService.FindTaskRun(running.TaskRunID); stillRunning.Status != task.TaskStatusRunning {
		t.Fatalf("the running task is left alone, got %q", stillRunning.Status)
	}
}

func TestAStopCommandInASessionStopsTheTaskInsteadOfBecomingOne(t *testing.T) {
	connectorRuntime, _, _ := newStubbedTestConnectorRuntime(t)
	running := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1"}, "메시지 앱 정리")
	event := testInboundEvent("message-stop-command")
	isRootMessage := false
	event.IsThread = &isRootMessage
	event.Prompt = "/stop"
	sessionTurn := connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", func(context.Context, ReplyTarget, OutboundReply) (string, error) {
		return "dispatch-1", nil
	})

	if !sessionTurn.ApplyTaskControl(context.Background()) {
		t.Fatal("/stop in a session was not taken as the control command")
	}
	if stopped, _ := connectorRuntime.taskRunService.FindTaskRun(running.TaskRunID); stopped.Status != task.TaskStatusCancelled {
		t.Fatalf("/stop has to stop the running task, got %q", stopped.Status)
	}
}
