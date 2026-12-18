package acpsession

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func runningRunInTheConversation(t *testing.T, taskRunService *task.TaskRunService) agentcontract.TaskRun {
	t.Helper()
	taskRun := taskRunService.CreateTaskRunWithOrigin("person-sample", task.TaskRunOrigin{ConversationID: parkedConversationID}, "메시지 앱 정리")
	running, errorValue := taskRunService.AdvanceTaskRun(taskRun.TaskRunID, "planner")
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	taskRunService.RegisterTaskRunCancel(running.TaskRunID, func() {})
	return running
}

func (plane *parkingPlane) tellOfAMessageDuringTheTurn(t *testing.T, sessionID acp.SessionId, text string) MessageDuringTurnAnswer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, errorValue := plane.connection.CallExtension(ctx, MessageDuringTurnExtensionMethod, MessageDuringTurn{
		SessionID: string(sessionID),
		Prompt:    []acp.ContentBlock{acp.TextBlock(text)},
		Meta:      map[string]any{MessageMetaKey: map[string]any{"messageID": "message-during-turn"}},
	})
	if errorValue != nil {
		t.Fatalf("the relay's message was refused: %v", errorValue)
	}
	answer := MessageDuringTurnAnswer{}
	if errorValue := json.Unmarshal(response, &answer); errorValue != nil {
		t.Fatalf("the answer %s is not a MessageDuringTurnAnswer: %v", response, errorValue)
	}
	return answer
}

func TestAStopSentWhileTheTurnRunsStopsItThenAndStartsNothing(t *testing.T) {
	plane := aParkingPlane(t, "")
	sessionID := openSessionForTest(t, plane.connection, sessionMeta("sample@example.test", parkedConversationID))
	running := runningRunInTheConversation(t, plane.taskRunService)

	answer := plane.tellOfAMessageDuringTheTurn(t, sessionID, "/stop")

	if !answer.IsSettled {
		t.Fatal("a stop sent during the turn was left to wait for the turn it stops")
	}
	if stopped, _ := plane.taskRunService.FindTaskRun(running.TaskRunID); stopped.Status != task.TaskStatusCancelled {
		t.Fatalf("the running run has to stop, got %q", stopped.Status)
	}
	if launches := plane.launches(); len(launches) != 0 {
		t.Fatalf("a stop starts no turn, got %d", len(launches))
	}
}

func TestAStopPromptedOnItsOwnStopsTheRunInsteadOfBecomingATask(t *testing.T) {
	plane := aParkingPlane(t, "")
	sessionID := openSessionForTest(t, plane.connection, sessionMeta("sample@example.test", parkedConversationID))
	running := runningRunInTheConversation(t, plane.taskRunService)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, errorValue := plane.connection.Prompt(ctx, acp.PromptRequest{SessionId: sessionID, Prompt: []acp.ContentBlock{acp.TextBlock("/stop")}}); errorValue != nil {
		t.Fatalf("prompt: %v", errorValue)
	}

	if stopped, _ := plane.taskRunService.FindTaskRun(running.TaskRunID); stopped.Status != task.TaskStatusCancelled {
		t.Fatalf("/stop has to stop the running run, got %q", stopped.Status)
	}
	if launches := plane.launches(); len(launches) != 0 {
		t.Fatalf("/stop was launched as a task %d times; it is a command", len(launches))
	}
}
