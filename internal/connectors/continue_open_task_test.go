//go:build !nobundledharness

package connectors

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestUserSteerTaskProfileSourceReferenceResolvesRealPlatform(t *testing.T) {
	profile := userSteerTaskProfile("mattermost", "task-1", "")
	if platformFromSourceReference(profile.sourceReference) != "mattermost" {
		t.Fatalf("steer source reference must resolve the real platform, got %q", profile.sourceReference)
	}
}

func TestPlatformFromSourceReferenceRejectsResumePrefixes(t *testing.T) {
	for _, sourceReference := range []string{"auto_resume:task-1", "user_steer:task-1", "steer:task-1"} {
		if platform := platformFromSourceReference(sourceReference); platform != "" {
			t.Fatalf("non-adapter resume prefix must not resolve as a platform, %q gave %q", sourceReference, platform)
		}
	}
	if platformFromSourceReference("mattermost:thread:abc") != "mattermost" {
		t.Fatal("a real platform prefix must still resolve")
	}
}

func TestAnAnswerReplacesTheObjectiveTheTaskStoppedOn(t *testing.T) {
	stoppedToAsk := []task.TaskEvent{{Name: "agent.goal.waiting_user_input", Body: `{"goalID":"task-1","currentObjective":"the request lacks detail, so it has to be confirmed","status":"waiting_user_input"}`}}
	answered := "register the 18 August Busan supplier meeting as a completed task"

	activeGoal := interruptedTaskActiveGoalWithInstruction(task.TaskRun{TaskRunID: "task-1", Prompt: "해줘"}, stoppedToAsk, "note", answered)

	if activeGoal.CurrentObjective != answered {
		t.Fatalf("a task that stopped to ask keeps asking until the answer becomes its objective, got %q", activeGoal.CurrentObjective)
	}
}

func TestARestartCarriesNoAnswerAndKeepsTheObjective(t *testing.T) {
	inProgress := []task.TaskEvent{{Name: "agent.goal.waiting_user_input", Body: `{"goalID":"task-1","currentObjective":"draft the quarterly report","status":"active"}`}}

	activeGoal := interruptedTaskActiveGoalWithInstruction(task.TaskRun{TaskRunID: "task-1", Prompt: "해줘"}, inProgress, "note", "")

	if activeGoal.CurrentObjective != "draft the quarterly report" {
		t.Fatalf("a restart said nothing new, so the work in flight stands, got %q", activeGoal.CurrentObjective)
	}
}

// The incident this guards: a task paused on "delete the duplicate post"
// absorbed "edit the post and add the image instead" as a steer, kept its
// precomputed continue_task routing with the old delete contract, and executed
// a delete approved for the old objective. A steer that carries the person's
// words must go back through intake with nothing precomputed and no approval
// carried over.
func TestASteerWithNewWordsLaunchesThroughIntakeAgain(t *testing.T) {
	launchRequest := agentruntime.TaskLaunchRequest{
		Prompt:                 "두 번째로 중복 올린 글 삭제해줘.",
		IsRuntimeRestartResume: true,
	}
	event := PlatformInboundEvent{Prompt: "삭제가 아니라 글을 수정해서 원본 이미지도 넣어줘"}

	steered := continuedTaskLaunchRequest(launchRequest, event, "게시글 수정 및 원본 이미지 추가")

	if steered.Prompt != "삭제가 아니라 글을 수정해서 원본 이미지도 넣어줘" {
		t.Fatalf("the person's own words must drive the re-intake, got %q", steered.Prompt)
	}
	if steered.IsRuntimeRestartResume {
		t.Fatal("a steered launch is a new ask, not a restart resume")
	}
}

func TestASteerWithNothingNewKeepsTheResumeShape(t *testing.T) {
	launchRequest := agentruntime.TaskLaunchRequest{
		Prompt:                 "해줘",
		IsRuntimeRestartResume: true,
	}

	steered := continuedTaskLaunchRequest(launchRequest, PlatformInboundEvent{}, "")

	if !steered.IsRuntimeRestartResume {
		t.Fatal("a steer that says nothing new resumes the task as it was")
	}
}

func openTurnFor(connectorRuntime *ConnectorRuntime, event PlatformInboundEvent) *inboundTurn {
	return connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", func(context.Context, ReplyTarget, OutboundReply) (string, error) { return "dispatch-1", nil }).turn
}

func TestATaskThatCannotBeContinuedLeavesTheMessageToANewTurn(t *testing.T) {
	connectorRuntime, _, _ := newStubbedTestConnectorRuntime(t)
	openTask := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1"}, "보고서 만들어")
	turn := openTurnFor(connectorRuntime, testInboundEvent("message-continue"))

	_, isSettled, errorValue := connectorRuntime.continueOpenTask(context.Background(), turn, openTask)

	if errorValue != nil || isSettled || !turn.clearsActiveGoal {
		t.Fatalf("the message has to be answered by a turn of its own: settled=%v clears=%v error=%v", isSettled, turn.clearsActiveGoal, errorValue)
	}
	if connectorTaskEventsContain(connectorRuntime, openTask.TaskRunID, agentcontract.TaskEventTaskSteerRequested, "") {
		t.Fatal("a message was written to a task nobody will continue")
	}
}

func TestContinuingAnOpenTaskImportsTheFilesOfTheMessage(t *testing.T) {
	connectorRuntime, adapter, harness := newStubbedTestConnectorRuntime(t)
	harness.Reply = "이어서 진행하겠습니다."
	openTask := seedRunningTaskRun(t, connectorRuntime.taskRunService, task.TaskRunOrigin{ConversationID: "direct-1"}, "글 수정해줘")
	connectorRuntime.taskRunService.AppendTaskEvent(openTask.TaskRunID, agentcontract.TaskEventAgentTaskLaunched,
		`{"sourceReference":"test:thread:abc","platform":"test","conversationID":"direct-1","replyTargetID":"reply-target-1","requesterPersonID":"person-1"}`)
	event := testInboundEvent("message-with-a-picture")
	event.Context.InputAttachments = []InputAttachment{{Platform: "test", URL: "https://relay.test/media/abc.png", MessageID: "message-with-a-picture", Filename: "image", ContentType: "image/png"}}

	_, isSettled, errorValue := connectorRuntime.continueOpenTask(context.Background(), openTurnFor(connectorRuntime, event), openTask)

	if errorValue != nil || !isSettled {
		t.Fatalf("the open task was not continued: settled=%v error=%v", isSettled, errorValue)
	}
	if len(adapter.inputAttachmentImportRequests) == 0 || len(adapter.inputAttachmentImportRequests[0].InputAttachments) != 1 {
		t.Fatalf("the picture was left behind: %+v", adapter.inputAttachmentImportRequests)
	}
}
