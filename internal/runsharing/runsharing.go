package runsharing

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type State string

const (
	StateRequested State = "requested"
	StateShared    State = "shared"
	StateDeclined  State = "declined"
)

type Reader struct {
	PersonID    string    `json:"personID"`
	DisplayName string    `json:"displayName,omitempty"`
	State       State     `json:"state"`
	ChangedAt   time.Time `json:"changedAt"`
}

type request struct {
	ReaderPersonID string         `json:"readerPersonID"`
	PageURL        string         `json:"pageURL,omitempty"`
	Question       PostedQuestion `json:"question"`
}

type answer struct {
	ReaderPersonID string `json:"readerPersonID"`
	IsShared       bool   `json:"isShared"`
}

func answerBody(readerPersonID string, isShared bool) string {
	return marshal(answer{ReaderPersonID: readerPersonID, IsShared: isShared})
}

func ReadersOf(events []agentcontract.TaskEvent) []Reader {
	readers := []Reader{}
	for _, event := range events {
		reader, isAboutReading := readerNamedBy(event)
		if !isAboutReading {
			continue
		}
		index := slices.IndexFunc(readers, func(known Reader) bool { return known.PersonID == reader.PersonID })
		if index < 0 {
			readers = append(readers, reader)
			continue
		}
		readers[index] = reader
	}
	return readers
}

func ReaderOf(events []agentcontract.TaskEvent, personID string) (Reader, bool) {
	readers := ReadersOf(events)
	index := slices.IndexFunc(readers, func(reader Reader) bool { return reader.PersonID == personID })
	if personID == "" || index < 0 {
		return Reader{}, false
	}
	return readers[index], true
}

func IsSharedWith(events []agentcontract.TaskEvent, personID string) bool {
	reader, isKnown := ReaderOf(events, personID)
	return isKnown && reader.State == StateShared
}

func latestRequestOf(events []agentcontract.TaskEvent, personID string) request {
	for _, event := range slices.Backward(events) {
		var asked request
		if event.Name == task.TaskEventRunContentRequested && json.Unmarshal([]byte(event.Body), &asked) == nil && asked.ReaderPersonID == personID {
			return asked
		}
	}
	return request{}
}

func readerNamedBy(event agentcontract.TaskEvent) (Reader, bool) {
	if event.Name != task.TaskEventRunContentRequested && event.Name != task.TaskEventRunContentAnswered {
		return Reader{}, false
	}
	var recorded answer
	if json.Unmarshal([]byte(event.Body), &recorded) != nil || recorded.ReaderPersonID == "" {
		return Reader{}, false
	}
	return Reader{PersonID: recorded.ReaderPersonID, State: stateOf(event.Name, recorded.IsShared), ChangedAt: event.CreatedAt}, true
}

func stateOf(eventName string, isShared bool) State {
	if eventName == task.TaskEventRunContentRequested {
		return StateRequested
	}
	if isShared {
		return StateShared
	}
	return StateDeclined
}

func marshal(document any) string {
	body, errorValue := json.Marshal(document)
	if errorValue != nil {
		return "{}"
	}
	return string(body)
}
