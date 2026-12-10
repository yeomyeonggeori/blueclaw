package learning

import (
	"encoding/json"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	maximumOutcomeEvents       = 64
	maximumOutcomeExcerptBytes = 1024
	maximumOutcomeEventBytes   = 12 * 1024
)

type RecordedRun struct {
	TaskRun       agentcontract.TaskRun
	FinishMessage string
	ToolNames     []string
	Events        []agentcontract.TaskEvent
	LaunchError   error
}

type outcome struct {
	Status        agentcontract.TaskStatus `json:"status"`
	Result        excerpt                  `json:"result"`
	FailureReason excerpt                  `json:"failureReason"`
	FinishMessage excerpt                  `json:"finishMessage"`
	ToolNames     []string                 `json:"toolNames,omitempty"`
	Events        []outcomeEvent           `json:"events"`
	TotalEvents   int                      `json:"totalEventCount"`
	Error         string                   `json:"error,omitempty"`
}

type excerpt struct {
	Value      string `json:"value,omitempty"`
	ByteLength int    `json:"byteLength"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type outcomeEvent struct {
	Name string  `json:"name"`
	Body excerpt `json:"body"`
}

func OutcomeOf(run RecordedRun) json.RawMessage {
	recorded := outcome{
		Status:        run.TaskRun.Status,
		Result:        excerptOf(run.TaskRun.Result, maximumOutcomeExcerptBytes),
		FailureReason: excerptOf(run.TaskRun.FailureReason, maximumOutcomeExcerptBytes),
		FinishMessage: excerptOf(run.FinishMessage, maximumOutcomeExcerptBytes),
		ToolNames:     append([]string{}, run.ToolNames...),
		Events:        outcomeEventsOf(run.Events),
		TotalEvents:   len(run.Events),
	}
	if run.LaunchError != nil {
		recorded.Error = run.LaunchError.Error()
	}
	document, errorValue := json.Marshal(recorded)
	if errorValue != nil {
		return json.RawMessage(`{"error":"could not serialize task outcome"}`)
	}
	return document
}

func outcomeEventsOf(allEvents []agentcontract.TaskEvent) []outcomeEvent {
	events := withoutModelCalls(allEvents)
	if len(events) > maximumOutcomeEvents {
		events = events[len(events)-maximumOutcomeEvents:]
	}
	allowance := evenExcerptAllowance(events)
	recorded := make([]outcomeEvent, 0, len(events))
	for _, event := range events {
		recorded = append(recorded, outcomeEvent{Name: event.Name, Body: excerptOf(event.Body, allowance)})
	}
	return recorded
}

func evenExcerptAllowance(events []agentcontract.TaskEvent) int {
	low, high := 0, maximumOutcomeExcerptBytes
	for low < high {
		candidate := (low + high + 1) / 2
		if excerptBytesWithin(events, candidate) <= maximumOutcomeEventBytes {
			low = candidate
		} else {
			high = candidate - 1
		}
	}
	return low
}

func excerptBytesWithin(events []agentcontract.TaskEvent, allowance int) int {
	total := 0
	for _, event := range events {
		total += min(len(event.Body), allowance)
	}
	return total
}

func excerptOf(value string, maximumBytes int) excerpt {
	recorded := excerpt{ByteLength: len(value)}
	if len(value) <= maximumBytes {
		recorded.Value = value
		return recorded
	}
	recorded.Value = validUTF8Prefix(value, maximumBytes)
	recorded.Truncated = true
	return recorded
}

func validUTF8Prefix(value string, maximumBytes int) string {
	end := max(maximumBytes, 0)
	for end > 0 && end < len(value) && !isRuneStart(value[end]) {
		end--
	}
	return value[:end]
}

func isRuneStart(character byte) bool {
	return character&0xC0 != 0x80
}

func withoutModelCalls(events []agentcontract.TaskEvent) []agentcontract.TaskEvent {
	kept := []agentcontract.TaskEvent{}
	for _, event := range events {
		if event.Name != agentcontract.TaskEventLLMCall {
			kept = append(kept, event)
		}
	}
	return kept
}
