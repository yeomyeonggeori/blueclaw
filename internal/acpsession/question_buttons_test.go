package acpsession

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

func TestAQuestionReachesTheRelayWithTheButtonsItOffers(t *testing.T) {
	plane := aParkingPlane(t, "")
	openSessionForTest(t, plane.connection, sessionMeta("sample@example.test", parkedConversationID))

	taskRun := plane.parkARun(t)

	deliveries, hold := plane.deliveries(), plane.holds(taskRun.TaskRunID)[0]
	if len(deliveries) != 1 || deliveries[0].Reply == nil {
		t.Fatalf("the question reached the relay as %+v, so the messenger can draw no buttons", deliveries)
	}
	reply := deliveries[0].Reply
	if reply.ReplyKind != "approval_question" || reply.Interaction == nil || reply.Interaction.InteractionID != hold.ID || len(reply.Interaction.Options) != 2 {
		t.Fatalf("the question carried %+v, expected the approve and decline buttons of hold %s", reply, hold.ID)
	}
}

func TestAButtonPressedOverTheSessionSettlesTheQuestionWithoutReadingItsWords(t *testing.T) {
	plane := aParkingPlane(t, approvalgate.RejectOptionKey)
	sessionID := openSessionForTest(t, plane.connection, sessionMeta("sample@example.test", parkedConversationID))
	taskRun := plane.parkARun(t)
	hold := plane.holds(taskRun.TaskRunID)[0]

	plane.sayInTheThread(t, sessionID, "승인", MessageContext{
		MessageID:      "message-2",
		ReplyTargetID:  "thread-root",
		IsThread:       true,
		AnsweredChoice: &connectors.AnsweredChoice{InteractionID: hold.ID, Key: approvalgate.ApproveOptionKey},
	})

	if plane.reader.reads() != 0 {
		t.Fatalf("the pressed button was read as words %d times, so the press itself never reached the agent", plane.reader.reads())
	}
	if holds := plane.holds(taskRun.TaskRunID); len(holds) != 1 || holds[0].State != holdrecord.StateApproved {
		t.Fatalf("holds %+v: expected the hold approved by the button that was pressed", holds)
	}
}
