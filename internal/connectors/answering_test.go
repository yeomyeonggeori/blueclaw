//go:build !nobundledharness

package connectors

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract/harnesstest"
)

func openedTurnForTest(t *testing.T, conversationType string, sendReply ReplySender) (*SessionTurn, *task.TaskRunService, task.TaskRun) {
	t.Helper()
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	harness := harnesstest.New(taskRunService)
	connectorRuntime, _ := connectorRuntimeForHarness(t, harness, harnessGateway(harness), harness, taskRunService, testLanguageModel{reply: "stub"})
	event := testInboundEvent("message-1")
	event.Context.ConversationType = conversationType
	taskRun := taskRunService.CreateTaskRun("person-1", event.ConversationID, "표로 정리해줘")
	return connectorRuntime.OpenSessionTurn(context.Background(), event, "person-1", sendReply), taskRunService, taskRun
}

func TestAnAnswerNamesEveryMessageItWasWrittenAfterReading(t *testing.T) {
	var answered []string
	sessionTurn, taskRunService, taskRun := openedTurnForTest(t, "direct", func(_ context.Context, _ ReplyTarget, reply OutboundReply) (string, error) {
		answered = FactsOfReply(reply).AnsweredMessageIDs
		return "answer-1", nil
	})
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskSteerRequested, `{"messageID":"message-2"}`)
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskSteerApplied, `{"messageID":"message-2"}`)
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskSteerRequested, `{"messageID":"message-3"}`)

	taskRun.Status = task.TaskStatusCompleted
	if errorValue := sessionTurn.DeliverReply(context.Background(), agentcontract.AgentTurnResult{TaskRun: taskRun, FinishMessage: "정리했습니다."}); errorValue != nil {
		t.Fatal(errorValue)
	}

	if expected := []string{"message-1", "message-2"}; !slices.Equal(answered, expected) {
		t.Fatalf("the answer names %q, expected what was read and not what was only sent: %q", answered, expected)
	}
}

func TestAStoppedRunAnswersEveryMessageItWasSent(t *testing.T) {
	var answered []string
	sessionTurn, taskRunService, taskRun := openedTurnForTest(t, "direct", func(_ context.Context, _ ReplyTarget, reply OutboundReply) (string, error) {
		answered = FactsOfReply(reply).AnsweredMessageIDs
		return "answer-1", nil
	})
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskSteerRequested, `{"messageID":"message-2"}`)
	stoppedRun, errorValue := taskRunService.CancelTaskRunWithReason(taskRun.TaskRunID, "person-1", task.CancelReasonStoppedInItsThread)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if errorValue := sessionTurn.DeliverReply(context.Background(), agentcontract.AgentTurnResult{TaskRun: stoppedRun}); errorValue != nil {
		t.Fatal(errorValue)
	}

	if expected := []string{"message-1", "message-2"}; !slices.Equal(answered, expected) {
		t.Fatalf("the stop answered %q, expected everything sent before it: %q", answered, expected)
	}
}

func TestWorkThatEndsWithoutAWordIsAFailureOnlyWhereAnAnswerIsOwed(t *testing.T) {
	refusal := errors.New("chatd refused the post with 503")
	for conversationType, isOwed := range map[string]bool{"direct": true, "channel": false} {
		sessionTurn, _, taskRun := openedTurnForTest(t, conversationType, func(context.Context, ReplyTarget, OutboundReply) (string, error) {
			return "", refusal
		})
		taskRun.Status = task.TaskStatusCompleted
		errorValue := sessionTurn.DeliverReply(context.Background(), agentcontract.AgentTurnResult{TaskRun: taskRun, FinishMessage: "정리했습니다."})
		if errors.Is(errorValue, ErrLeftUnanswered) != isOwed || errors.Is(errorValue, refusal) != isOwed {
			t.Errorf("a %s left without an answer reported %v", conversationType, errorValue)
		}
	}
}

func TestARunFinishedByTheRestartIsNotAnsweredTwice(t *testing.T) {
	said := 0
	sessionTurn, taskRunService, taskRun := openedTurnForTest(t, "direct", func(context.Context, ReplyTarget, OutboundReply) (string, error) {
		said++
		return "answer-1", nil
	})
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskAutoResumeAttempted, `{}`)
	taskRunService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventTaskRunning, `{}`)
	taskRun.Status, taskRun.Result = task.TaskStatusCompleted, "정리했습니다."

	if errorValue := sessionTurn.DeliverReplyOfSettledRun(context.Background(), taskRun); errorValue != nil || said != 0 {
		t.Fatalf("the reply waiting in the outbox was said %d more times: %v", said, errorValue)
	}
}
