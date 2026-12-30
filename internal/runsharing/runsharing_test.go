package runsharing

import (
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func recorded(minute int, name string, body string) agentcontract.TaskEvent {
	return agentcontract.TaskEvent{Name: name, Body: body, CreatedAt: time.Date(2026, time.December, 30, 9, minute, 0, 0, time.UTC)}
}

func TestTheLatestWordDecidesWhoMayRead(t *testing.T) {
	asked := recorded(1, task.TaskEventRunContentRequested, `{"readerPersonID":"admin-1"}`)
	shared := recorded(2, task.TaskEventRunContentAnswered, answerBody("admin-1", true))
	withdrawn := recorded(3, task.TaskEventRunContentAnswered, answerBody("admin-1", false))
	askedAgain := recorded(4, task.TaskEventRunContentRequested, `{"readerPersonID":"admin-1"}`)
	for name, expected := range map[string]struct {
		events []agentcontract.TaskEvent
		state  State
	}{
		"asked":       {[]agentcontract.TaskEvent{asked}, StateRequested},
		"shared":      {[]agentcontract.TaskEvent{asked, shared}, StateShared},
		"withdrawn":   {[]agentcontract.TaskEvent{asked, shared, withdrawn}, StateDeclined},
		"asked again": {[]agentcontract.TaskEvent{asked, shared, withdrawn, askedAgain}, StateRequested},
	} {
		reader, isKnown := ReaderOf(expected.events, "admin-1")
		if !isKnown || reader.State != expected.state || !reader.ChangedAt.Equal(expected.events[len(expected.events)-1].CreatedAt) {
			t.Errorf("%s: the reader is %+v, want %s", name, reader, expected.state)
		}
		if IsSharedWith(expected.events, "admin-1") != (expected.state == StateShared) {
			t.Errorf("%s: sharing disagrees with the state", name)
		}
	}
}

func TestSharingWithOnePersonLetsNobodyElseIn(t *testing.T) {
	events := []agentcontract.TaskEvent{
		recorded(1, task.TaskEventRunContentAnswered, answerBody("admin-1", true)),
		recorded(2, task.TaskEventRunContentAnswered, `{"isShared":true}`),
		recorded(3, task.TaskEventRunContentAnswered, `not a document`),
		recorded(4, "agent.reply.sent", answerBody("admin-2", true)),
	}
	for _, personID := range []string{"admin-2", "", " "} {
		if IsSharedWith(events, personID) {
			t.Errorf("%q may read a run nobody shared with them", personID)
		}
	}
	if readers := ReadersOf(events); len(readers) != 1 || readers[0].PersonID != "admin-1" {
		t.Fatalf("the readers are %+v", readers)
	}
}
