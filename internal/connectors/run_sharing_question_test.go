//go:build !nobundledharness

package connectors

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	privateRequest = "find the salary table"
	runPageURL     = "https://company.example.com/runs/1"
)

type sharingWorder struct{ testLanguageModel }

func (sharingWorder) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	return model.StructuredResponse{Content: `{"message":"worded for them"}`}, nil
}

type sharingQuestion struct {
	fixture *threadAskFixture
	run     task.TaskRun
}

func askToShare(t *testing.T) *sharingQuestion {
	t.Helper()
	fixture := newThreadAskFixture(t, threadAskScript{})
	accounts := fixedPlatformAccounts{{Platform: "test", ExternalUserID: "sender-user", PersonID: "person-1"}, {Platform: "test", ExternalUserID: "admin-user", PersonID: "person-2"}}
	fixture.connectorRuntime.UseRequesterDirectMessages(func(_ context.Context, _ string, externalUserID string) (string, string, error) {
		return "direct-" + externalUserID, "direct-" + externalUserID, nil
	}, accounts)
	fixture.connectorRuntime.identityService.RememberPlatformAccount(identity.PlatformAccountIdentity{Platform: "test", ExternalUserID: "sender-user", Email: "invited@example.com"})
	fixture.connectorRuntime.UseNoticeLanguageModel(sharingWorder{})
	run := fixture.connectorRuntime.taskRunService.CreateTaskRun("person-1", "conversation-1", privateRequest)
	if errorValue := fixture.connectorRuntime.RunSharingDesk().Ask(context.Background(), runsharing.Question{TaskRun: run, ReaderPersonID: "person-2", PageURL: runPageURL}); errorValue != nil {
		t.Fatal(errorValue)
	}
	return &sharingQuestion{fixture: fixture, run: run}
}

func (question *sharingQuestion) press(personID string, interactionID string, key string) ParkedAnswer {
	event := directMessageReply("message-2", "")
	event.AnsweredChoice = &AnsweredChoice{InteractionID: interactionID, Key: key}
	return question.fixture.connectorRuntime.OpenSessionTurn(context.Background(), event, personID, question.fixture.adapter.SendReply).AnswerParkedQuestion(context.Background())
}

func (question *sharingQuestion) isShared() bool {
	return runsharing.IsSharedWith(question.fixture.connectorRuntime.taskRunService.ListTaskEvent(question.run.TaskRunID), "person-2")
}

func TestThePersonARunBelongsToIsAskedInTheirDirectMessageAndAnswersThere(t *testing.T) {
	for key, isShared := range map[string]bool{"approve": true, "reject": false} {
		question := askToShare(t)
		asked := question.fixture.adapter.sentReplies[0]
		if asked.target.ConversationID != "direct-sender-user" || asked.interaction == nil || asked.interaction.TargetPlatformUserID != "sender-user" || !strings.HasSuffix(asked.message, runPageURL) {
			t.Fatalf("the question went out as %+v", asked)
		}

		answer := question.press("person-1", asked.interaction.InteractionID, key)

		if !answer.IsAnswer || answer.ShouldResume || question.isShared() != isShared {
			t.Fatalf("%s: settled as %+v, shared %v", key, answer, question.isShared())
		}
		closed := question.fixture.adapter.interactionsResolved()
		if len(closed) != 1 || closed[0].interactionID != asked.interaction.InteractionID || closed[0].choiceKey != key {
			t.Fatalf("%s: the question was closed as %+v", key, closed)
		}
		told := question.fixture.adapter.sentReplies[len(question.fixture.adapter.sentReplies)-1]
		if len(question.fixture.adapter.sentReplies) != 2 || told.target.ConversationID != "direct-admin-user" || told.interaction != nil {
			t.Fatalf("%s: the administrator was told %+v", key, told)
		}
	}
}

func TestAPressDecidesNothingForSomebodyElseOrWithAnotherKey(t *testing.T) {
	question := askToShare(t)
	interactionID := question.fixture.adapter.sentReplies[0].interaction.InteractionID
	question.press("person-2", interactionID, "approve")
	question.press("person-1", interactionID, "anything")
	question.press("person-1", strings.Replace(interactionID, question.run.TaskRunID, "another-run", 1), "approve")

	if question.isShared() || len(question.fixture.adapter.interactionsResolved()) != 0 {
		t.Fatal("a press that was not the requester's answer shared the run")
	}
}
