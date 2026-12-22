package acpsession

import (
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestAConversationStaysServedUntilItsLastSessionCloses(t *testing.T) {
	routes := NewSessionRoutes(silentLogger())
	conversation := SessionContext{Addressing: Addressing{Platform: "buzz", ConversationID: "conversation-1"}}
	routes.hold(conversation, "session-1", nil)
	routes.hold(conversation, "session-2", nil)

	routes.release(conversation, "session-2")

	if route, isFound := routes.routeFor("buzz", "conversation-1"); !isFound || route.sessionID != "session-1" {
		t.Fatalf("closing one of two sessions left the conversation with %+v, expected the other session", route)
	}
	routes.release(conversation, "session-1")
	if routes.Serves("buzz", "conversation-1") {
		t.Fatal("a conversation with no session left is still served")
	}
}

func TestAQuestionNeverPostedIsPostedOnceHoweverManySessionsTheConversationHas(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	waitingRun, _ := runParkedInTheThread(t, taskRunService, heldCallForTest())
	connection := reconnectedPair(t, &recordingLauncher{}, &recordingClient{}, taskRunService)

	for _, sessionID := range []string{"session-1", "session-2", "session-3"} {
		if errorValue := loadSessionForTest(t, connection, acp.SessionId(sessionID), sessionMeta("sample@example.test", "conversation-1")); errorValue != nil {
			t.Fatalf("load session: %v", errorValue)
		}
	}

	awaitConnectorReplies(t, taskRunService, waitingRun.TaskRunID, agentcontract.TaskEventConnectorReplySent)
	time.Sleep(200 * time.Millisecond)
	if sent := connectorRepliesRecorded(t, taskRunService, waitingRun.TaskRunID, agentcontract.TaskEventConnectorReplySent); len(sent) != 1 {
		t.Fatalf("three sessions of one conversation posted the question %d times, expected once", len(sent))
	}
}
