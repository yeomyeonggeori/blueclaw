//go:build !nobundledharness

package connectors

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/identity"
)

type addressingFixture struct {
	connectorRuntime *ConnectorRuntime
}

func requesterWithAccounts(t *testing.T, externalUserIDs ...string) addressingFixture {
	t.Helper()
	fixture := newThreadAskFixture(t, threadAskScript{})
	for _, externalUserID := range externalUserIDs {
		fixture.connectorRuntime.identityService.RememberPlatformAccount(identity.PlatformAccountIdentity{Platform: "test", ExternalUserID: externalUserID, Email: "invited@example.com"})
	}
	return addressingFixture{connectorRuntime: fixture.connectorRuntime}
}

func (fixture addressingFixture) targetOfAQuestionSentBy(senderID string) string {
	turn := &inboundTurn{platform: "test", event: PlatformInboundEvent{Platform: "test", ConversationID: "conversation-1", ReplyTargetID: "conversation-1", SenderID: senderID}}
	return fixture.connectorRuntime.addressedInteraction(&AskInteraction{InteractionID: "hold-1"}, "run-1", "person-1", turn).TargetPlatformUserID
}

func TestAQuestionPostedWithoutASenderIsAddressedToTheRequester(t *testing.T) {
	fixture := requesterWithAccounts(t, "requester-account")

	if target := fixture.targetOfAQuestionSentBy(""); target != "requester-account" {
		t.Fatalf("the question was addressed to %q, expected the requester's account", target)
	}
}

func TestAQuestionPostedOnSomeoneElsesTurnIsAddressedToTheRequester(t *testing.T) {
	fixture := requesterWithAccounts(t, "requester-account")

	if target := fixture.targetOfAQuestionSentBy("someone-else"); target != "requester-account" {
		t.Fatalf("the question was addressed to %q, expected the requester's account rather than whoever sent the turn", target)
	}
}

func TestARequesterWithTwoAccountsIsAskedOnTheOneTheyWroteFrom(t *testing.T) {
	fixture := requesterWithAccounts(t, "phone-account", "laptop-account")

	if target := fixture.targetOfAQuestionSentBy("phone-account"); target != "phone-account" {
		t.Fatalf("the question was addressed to %q, expected the account the requester wrote from", target)
	}
}

func TestARequesterWithTwoAccountsWhoDidNotWriteIsNotGuessed(t *testing.T) {
	fixture := requesterWithAccounts(t, "phone-account", "laptop-account")

	if target := fixture.targetOfAQuestionSentBy(""); target != "" {
		t.Fatalf("the question was addressed to %q, expected no target when the requester's account is ambiguous", target)
	}
}
