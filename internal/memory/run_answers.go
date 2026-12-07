package memory

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/bluememo"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type answeredResult struct {
	agentcontract.ToolCallResult
	Output toolcontract.ToolOutput `json:"output"`
}

func answersOf(events []agentcontract.TaskEvent, isAnsweredByTheRecord func(toolName string) bool) bluememo.Statements {
	answers := bluememo.Statements{}
	if isAnsweredByTheRecord == nil {
		return answers
	}
	for _, event := range events {
		toolName, isResult := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventResultSuffix)
		if !isResult || !isAnsweredByTheRecord(toolName) {
			continue
		}
		var answered answeredResult
		if json.Unmarshal([]byte(event.Body), &answered) != nil || !answered.Succeeded() {
			continue
		}
		for index, row := range answered.rows() {
			answers = append(answers, bluememo.Memory{MemoryID: fmt.Sprintf("answer-%s-%d", answered.ObservationID, index), Content: row})
		}
	}
	return answers
}

// rows reads the structured answer rather than the summary, which is cut
// short once an answer is long, so a statement about its last row still
// meets that row.
func (answered answeredResult) rows() []string {
	if len(answered.Output.Data) > 0 {
		return rowsIn(answered.Output.Data)
	}
	if summary := strings.TrimSpace(answered.Summary); summary != "" {
		return []string{summary}
	}
	return nil
}

func rowsIn(data json.RawMessage) []string {
	var value any
	if json.Unmarshal(data, &value) != nil {
		return nil
	}
	rows := []string{}
	collectRows(value, &rows)
	if len(rows) == 0 {
		return []string{string(data)}
	}
	return rows
}

func collectRows(value any, rows *[]string) {
	switch typed := value.(type) {
	case []any:
		for _, element := range typed {
			if _, isObject := element.(map[string]any); !isObject {
				collectRows(element, rows)
				continue
			}
			if encoded, errorValue := json.Marshal(element); errorValue == nil {
				*rows = append(*rows, string(encoded))
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			collectRows(typed[key], rows)
		}
	}
}
