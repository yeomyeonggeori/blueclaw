//go:build !nobundledharness

package connectors

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestTheCallAReplyWouldApproveIsNamedWithWhatItDoes(t *testing.T) {
	fixture := newThreadAskFixture(t, deleteApprovalScript())
	fixture.parkOnTheDeleteQuestion(t)

	awaitedCall, isAwaiting := fixture.connectorRuntime.CallAwaitingReply("person-1", "test", placementOf(threadReplyEvent("message-2", "승인")))

	if expected := (approvalgate.AwaitedCall{ToolName: "event_delete", SideEffectClass: toolcontract.ToolSideEffectDestructive}); !isAwaiting || awaitedCall != expected {
		t.Fatalf("the reply would approve %+v (awaiting %v), expected %+v", awaitedCall, isAwaiting, expected)
	}
	if awaitedCall, isAwaiting := fixture.connectorRuntime.CallAwaitingReply("person-1", "test", placementOf(rootReplyEvent("message-2", "승인"))); isAwaiting {
		t.Fatalf("a message outside the question's thread was said to approve %+v", awaitedCall)
	}
	if awaitedCall, isAwaiting := fixture.connectorRuntime.CallAwaitingReply("person-2", "test", placementOf(threadReplyEvent("message-2", "승인"))); isAwaiting {
		t.Fatalf("another person's reply was said to approve %+v", awaitedCall)
	}
}

func TestAReplyOnAConversationWithNoThreadsApprovesTheCallAskedThere(t *testing.T) {
	fixture := newThreadAskFixture(t, deleteApprovalScript(`{"answer":"approve"}`))
	parked := fixture.handle(t, unthreadedConversationEvent("message-1", threadAskRequest))
	reply := unthreadedConversationEvent("message-2", "승인")

	if _, isAwaiting := fixture.connectorRuntime.CallAwaitingReply("person-1", "test", placementOf(reply)); !isAwaiting {
		t.Fatal("no reply on the conversation the question was asked on would answer it")
	}
	if status := fixture.taskRun(t, parked.TaskRunID).Status; status != task.TaskStatusWaitingApproval {
		t.Fatalf("asking what a reply would approve moved the run to %s", status)
	}
	if answered := fixture.handle(t, reply); answered.TaskRunID != parked.TaskRunID || fixture.invokedToolCount() != 1 {
		t.Fatalf("the reply landed on run %s with %d calls carried out, expected the approved call once on %s", answered.TaskRunID, fixture.invokedToolCount(), parked.TaskRunID)
	}
}

func unthreadedConversationEvent(messageID string, prompt string) PlatformInboundEvent {
	event := threadReplyEvent(messageID, prompt)
	event.ReplyTargetID = event.ConversationID
	event.IsThread = nil
	return event
}
