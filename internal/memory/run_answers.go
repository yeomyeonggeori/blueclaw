package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/yeomyeonggeori/bluememo"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

// runAnswers is the layer of what a run's record tools answered. The record
// is read again whenever it is wanted, so a memory restating one of its rows
// would be a second copy that goes stale the day the record moves. A tool the
// record does not answer, such as a web search, is left out, so what it
// taught the run can still be remembered. Ranking here only orders what the
// judge is shown; the judge decides whether a statement says what a row said.
type runAnswers []bluememo.Memory

type answeredResult struct {
	agentcontract.ToolCallResult
	Output toolcontract.ToolOutput `json:"output"`
}

func answersOf(events []agentcontract.TaskEvent, isAnsweredByTheRecord func(toolName string) bool) runAnswers {
	answers := runAnswers{}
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

func (answers runAnswers) Search(_ context.Context, query string, limit int) ([]bluememo.RecalledMemory, error) {
	queryPairs := runePairs(query)
	ranked := []bluememo.RecalledMemory{}
	for _, answer := range answers {
		if shared := sharedCount(queryPairs, runePairs(answer.Content)); shared > 0 {
			ranked = append(ranked, bluememo.RecalledMemory{Memory: answer, Score: float64(shared) / float64(len(queryPairs))})
		}
	}
	sort.SliceStable(ranked, func(first, second int) bool { return ranked[first].Score > ranked[second].Score })
	return ranked[:min(len(ranked), limit)], nil
}

func runePairs(text string) map[string]bool {
	runes := []rune(strings.ToLower(strings.Join(strings.Fields(text), " ")))
	pairs := map[string]bool{}
	for index := 0; index+1 < len(runes); index++ {
		pairs[string(runes[index:index+2])] = true
	}
	return pairs
}

func sharedCount(first map[string]bool, second map[string]bool) int {
	count := 0
	for pair := range first {
		if second[pair] {
			count++
		}
	}
	return count
}
