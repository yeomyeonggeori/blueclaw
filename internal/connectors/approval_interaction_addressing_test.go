//go:build !nobundledharness

package connectors

import "testing"

func questionTurnWithoutASender(platform string) *inboundTurn {
	return &inboundTurn{platform: platform, event: PlatformInboundEvent{Platform: platform, ConversationID: "conversation-1", ReplyTargetID: "conversation-1"}}
}

func TestAQuestionPostedWithoutItsSenderIsAddressedToTheRequestersAccount(t *testing.T) {
	fixture := newThreadAskFixture(t, threadAskScript{})
	fixture.connectorRuntime.UseRequesterDirectMessages(openRequesterDirectMessage, requesterAccountsOnThePlatform())

	interaction := fixture.connectorRuntime.addressedInteraction(&AskInteraction{InteractionID: "hold-1"}, "run-1", "person-1", questionTurnWithoutASender("test"))

	if interaction.TargetPlatformUserID != "sender-user" {
		t.Fatalf("the question was addressed to %q, expected the requester's account on its platform", interaction.TargetPlatformUserID)
	}
}

func TestAQuestionIsNotAddressedToTheRequestersAccountOnAnotherPlatform(t *testing.T) {
	fixture := newThreadAskFixture(t, threadAskScript{})
	accounts := fixedPlatformAccounts{{Platform: "other", ExternalUserID: "elsewhere-user", PersonID: "person-1"}}
	fixture.connectorRuntime.UseRequesterDirectMessages(openRequesterDirectMessage, accounts)

	interaction := fixture.connectorRuntime.addressedInteraction(&AskInteraction{InteractionID: "hold-1"}, "run-1", "person-1", questionTurnWithoutASender("test"))

	if interaction.TargetPlatformUserID != "" {
		t.Fatalf("the question was addressed to %q, expected no target when the requester has no account on its platform", interaction.TargetPlatformUserID)
	}
}
