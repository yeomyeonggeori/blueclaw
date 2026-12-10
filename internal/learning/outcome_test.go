package learning

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestOutcomeKeepsTheStartOfAnOversizedEventInsteadOfDroppingIt(t *testing.T) {
	body := strings.Repeat("가", maximumOutcomeExcerptBytes)

	recorded := decodedOutcome(t, OutcomeOf(RecordedRun{Events: []agentcontract.TaskEvent{{Name: "tool.mail_search.result", Body: body}}}))

	event := recorded.Events[0].Body
	if !event.Truncated || event.ByteLength != len(body) || event.Value == "" || !strings.HasPrefix(body, event.Value) {
		t.Fatalf("expected the start of the body, its length and a truncation mark, got %+v", event)
	}
	if !utf8.ValidString(event.Value) {
		t.Fatalf("excerpt split a character: %q", event.Value[len(event.Value)-3:])
	}
}

func TestOutcomeStaysWithinItsEventBudget(t *testing.T) {
	events := []agentcontract.TaskEvent{}
	for range maximumOutcomeEvents {
		events = append(events, agentcontract.TaskEvent{Name: "tool.result", Body: strings.Repeat("x", maximumOutcomeExcerptBytes)})
	}

	recorded := decodedOutcome(t, OutcomeOf(RecordedRun{Events: events}))

	total := 0
	for _, event := range recorded.Events {
		total += len(event.Body.Value)
	}
	if total > maximumOutcomeEventBytes {
		t.Fatalf("event excerpts hold %d bytes, the budget is %d", total, maximumOutcomeEventBytes)
	}
}

func TestOutcomeKeepsTheLastEffectWhenEarlierReadsAreLarge(t *testing.T) {
	events := []agentcontract.TaskEvent{}
	for range 20 {
		events = append(events, agentcontract.TaskEvent{Name: "tool.task_list.result", Body: strings.Repeat("x", 4*maximumOutcomeExcerptBytes)})
	}
	events = append(events, agentcontract.TaskEvent{Name: "tool.task_add.requested", Body: `{"input":{"title":"견적서 재발송","type":"후속조치"}}`})

	recorded := decodedOutcome(t, OutcomeOf(RecordedRun{Events: events}))

	last := recorded.Events[len(recorded.Events)-1].Body
	if last.Truncated || !strings.Contains(last.Value, "후속조치") {
		t.Fatalf("the write the run ended on was cut: %+v", last)
	}
}

func decodedOutcome(t *testing.T, document json.RawMessage) outcome {
	t.Helper()
	var recorded outcome
	if errorValue := json.Unmarshal(document, &recorded); errorValue != nil {
		t.Fatal(errorValue)
	}
	return recorded
}
