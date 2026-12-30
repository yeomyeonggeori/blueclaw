package runsummary

import (
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const whatWasSaid = "the salary table"

func toolEvent(suffix string, body string) agentcontract.TaskEvent {
	return agentcontract.TaskEvent{Name: agentcontract.ToolTaskEventName("calendar__list_events", suffix), Body: body}
}

func everyKindOfEvent() []agentcontract.TaskEvent {
	return []agentcontract.TaskEvent{
		toolEvent(agentcontract.ToolTaskEventRequestedSuffix, `{"observationID":"call-1","toolName":"calendar__list_events","input":{"query":"`+whatWasSaid+`"},"sideEffectClass":"read"}`),
		toolEvent(agentcontract.ToolTaskEventResultSuffix, `{"observationID":"call-1","toolInput":{"query":"`+whatWasSaid+`"},"summary":"`+whatWasSaid+` artifacts/report/july.docx","effects":[{"objectType":"event","effect":"read","summary":"`+whatWasSaid+`"}],"failure":{"kind":"external","code":"quota_exceeded","userSafeSummary":"`+whatWasSaid+`"}}`),
		toolEvent(agentcontract.ToolTaskEventCancelledSuffix, `{"observationID":"call-2","toolName":"calendar__list_events","reason":"`+whatWasSaid+`","terminalStatus":"cancelled"}`),
		{Name: agentcontract.TaskEventLLMCall, Body: `{"kind":"chat","model":"z-ai/glm-5.3","costUSD":0.25,"latencyMs":900,"error":"` + whatWasSaid + `","fallbackReason":"` + whatWasSaid + `","attachmentDescriptions":["` + whatWasSaid + `"],"decisionAnswers":{"m1":{"reason":"` + whatWasSaid + `"}},"diagnosticIssues":[{"path":"` + whatWasSaid + `"}]}`},
		{Name: agentcontract.TaskEventAgentInstructionsLoaded, Body: `{"text":"` + whatWasSaid + `","skillDecisions":[{"name":"office","status":"selected","reason":"` + whatWasSaid + `"},{"name":"weather","status":"rejected"}]}`},
		{Name: agentcontract.TaskEventTaskTurnInput, Body: `{"Prompt":"` + whatWasSaid + `"}`},
		{Name: agentcontract.TaskEventAgentAction, Body: `{"message":"` + whatWasSaid + `"}`},
		{Name: "agent.an_event_nobody_has_written_yet", Body: `{"text":"` + whatWasSaid + `"}`},
	}
}

func TestASummaryNamesTheWorkAndLeavesOutWhatWasRead(t *testing.T) {
	summary := OfEvents(everyKindOfEvent())
	bodies := map[string]string{}
	for _, event := range summary {
		if strings.Contains(event.Body, whatWasSaid) {
			t.Errorf("%s still says %s", event.Name, event.Body)
		}
		bodies[event.Name] = event.Body
	}
	for name, kept := range map[string][]string{
		agentcontract.ToolTaskEventName("calendar__list_events", agentcontract.ToolTaskEventRequestedSuffix): {"call-1", "read"},
		agentcontract.ToolTaskEventName("calendar__list_events", agentcontract.ToolTaskEventResultSuffix):    {"call-1", "quota_exceeded", "artifacts/report/july.docx"},
		agentcontract.ToolTaskEventName("calendar__list_events", agentcontract.ToolTaskEventCancelledSuffix): {"call-2", "cancelled"},
		agentcontract.TaskEventLLMCall:                 {"z-ai/glm-5.3", "0.25", "900"},
		agentcontract.TaskEventAgentInstructionsLoaded: {"office"},
	} {
		for _, fact := range kept {
			if !strings.Contains(bodies[name], fact) {
				t.Errorf("%s lost %s and says %s", name, fact, bodies[name])
			}
		}
		delete(bodies, name)
	}
	if len(bodies) != 0 {
		t.Errorf("the summary also keeps %v", bodies)
	}
}

func TestASummaryKeepsTheRequestAndTheAnswerWhole(t *testing.T) {
	events := []agentcontract.TaskEvent{}
	for _, name := range task.EventsAForgottenRunKeeps() {
		events = append(events, agentcontract.TaskEvent{Name: name, Body: whatWasSaid})
	}
	if summary := OfEvents(events); !slices.Equal(summary, events) {
		t.Fatalf("the request and the answer became %+v", summary)
	}
}

func TestAFileIsKeptWithoutTheSentenceAroundIt(t *testing.T) {
	result := toolEvent(agentcontract.ToolTaskEventResultSuffix, `{"summary":"/home/person/artifacts/july.docx holds `+whatWasSaid+`","effects":[{"objectType":"file","effect":"created","path":"artifacts/report/july plan.docx"}]}`)
	body := OfEvents([]agentcontract.TaskEvent{result})[0].Body
	if strings.Contains(body, whatWasSaid) || !strings.Contains(body, `"artifactPaths":["/home/person/artifacts/july.docx","artifacts/report/july plan.docx"]`) {
		t.Fatalf("the result became %s", body)
	}
}

func TestSummarizingTwiceChangesNothing(t *testing.T) {
	once := OfEvents(everyKindOfEvent())
	if twice := OfEvents(once); !slices.Equal(once, twice) {
		t.Fatalf("a second pass turned %+v into %+v", once, twice)
	}
}

func TestAStoredAnswerIsReducedToTheFilesItNames(t *testing.T) {
	summary := OfArtifacts([]task.TaskArtifact{
		{TaskArtifactID: "with-file", Name: "tool.office_write.result", Body: `{"path":"artifacts/report/july.docx","text":"` + whatWasSaid + `"}`},
		{TaskArtifactID: "without-file", Name: "tool.web_search.result", Body: whatWasSaid},
	})
	if len(summary) != 1 || summary[0].TaskArtifactID != "with-file" || summary[0].Body != `{"artifactPaths":["artifacts/report/july.docx"]}` {
		t.Fatalf("the stored answers became %+v", summary)
	}
}
