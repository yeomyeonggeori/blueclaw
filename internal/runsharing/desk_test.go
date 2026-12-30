package runsharing

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

type notedMessenger struct {
	refusal error
	noted   []string
	closed  PostedQuestion
}

func (messenger *notedMessenger) AskToShare(_ context.Context, question Question) (PostedQuestion, error) {
	messenger.noted = append(messenger.noted, "asked "+question.TaskRun.RequesterPersonID)
	return PostedQuestion{Platform: "test", ConversationID: "direct-1", MessageID: "message-1"}, messenger.refusal
}

func (messenger *notedMessenger) CloseQuestion(_ context.Context, _ Question, posted PostedQuestion, state State) {
	messenger.closed = posted
	messenger.noted = append(messenger.noted, "closed "+string(state))
}

func (messenger *notedMessenger) TellReader(_ context.Context, question Question, state State) {
	messenger.noted = append(messenger.noted, "told "+question.ReaderPersonID+" "+string(state)+" "+question.PageURL)
}

func newDesk(messenger Messenger) (Desk, Question) {
	runs := task.NewTaskRunService(task.NewTaskEventService())
	run := runs.CreateTaskRun("person-1", "conversation-1", "find the salary table")
	return Desk{Runs: runs, Messenger: messenger}, Question{TaskRun: run, ReaderPersonID: "admin-1", PageURL: "https://company.example.com/runs/1"}
}

func TestAQuestionIsClosedOnceAndTheReaderHearsEveryChange(t *testing.T) {
	messenger := &notedMessenger{}
	desk, question := newDesk(messenger)
	if errorValue := desk.Ask(context.Background(), question); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, isShared := range []bool{true, true, false} {
		if _, _, errorValue := desk.Answer(context.Background(), question.TaskRun, "admin-1", isShared); errorValue != nil {
			t.Fatal(errorValue)
		}
	}

	expected := []string{"asked person-1", "closed shared", "told admin-1 shared " + question.PageURL, "told admin-1 declined " + question.PageURL}
	if !reflect.DeepEqual(messenger.noted, expected) || messenger.closed.MessageID != "message-1" {
		t.Fatalf("the messenger did %v and closed %+v", messenger.noted, messenger.closed)
	}
}

func TestAPersonWhoCannotBeAskedHasNoRequestRecorded(t *testing.T) {
	unreachable := errors.New("nowhere to ask them")
	desk, question := newDesk(&notedMessenger{refusal: unreachable})

	if errorValue := desk.Ask(context.Background(), question); !errors.Is(errorValue, unreachable) {
		t.Fatalf("asking answered %v", errorValue)
	}
	if _, isKnown := ReaderOf(desk.Runs.ListTaskEvent(question.TaskRun.TaskRunID), "admin-1"); isKnown {
		t.Fatal("a request nobody received was recorded")
	}
	if _, _, errorValue := desk.Answer(context.Background(), question.TaskRun, "admin-1", true); !errors.Is(errorValue, ErrNobodyAsked) {
		t.Fatalf("answering what was never asked gave %v", errorValue)
	}
}
