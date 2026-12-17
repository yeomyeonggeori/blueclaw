//go:build appliance && llmeval && !nobundledharness

package rehearsedlearning

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/defaultharness"
	"github.com/yeomyeonggeori/blueclaw/internal/defaultharness/e2e"
	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/skill"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/model/decisions"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
)

const (
	decisionsEndpoint = "https://openrouter.ai/api/alpha/decisions"
	primaryModel      = "meta/muse-ember"
	decisionModelName = "~typesafe/jev-latest"
	followUpType      = "후속조치"

	firstFollowUpPrompt  = "오늘 예시상사 미팅 후속으로 견적서 재발송 할 일 추가해줘"
	secondFollowUpPrompt = "예시물산 미팅 후속으로 샘플 발송 할 일도 추가해줘"
	heldOutRepeats       = 2
)

func TestMain(main *testing.M) {
	if os.Getenv("OPENROUTER_API_KEY") == "" || os.Getenv(e2e.ScenarioCapabilityCatalogVariable) == "" {
		fmt.Printf("the rehearsed learning evaluation needs OPENROUTER_API_KEY and %s\n", e2e.ScenarioCapabilityCatalogVariable)
		os.Exit(1)
	}
	if errorValue := e2e.UseBundledACPHarness(defaultharness.NewFactory); errorValue != nil {
		fmt.Println(errorValue)
		os.Exit(1)
	}
	os.Exit(main.Run())
}

type evidenceReport struct {
	History        []learning.Experience       `json:"history"`
	LiveReview     reviewEvidence              `json:"liveReview"`
	Controlled     map[string]reviewEvidence   `json:"controlled"`
	HeldOut        map[string]map[string][]int `json:"heldOut"`
	HeldOutDetails []heldOutRun                `json:"heldOutDetails"`
	WritesBefore   int                         `json:"writesBefore"`
	WritesAfter    int                         `json:"writesAfter"`
}

type reviewEvidence struct {
	Records []learning.ReviewRecord `json:"records"`
	Skills  []learning.Skill        `json:"skills"`
}

type heldOutRun struct {
	Arm         string          `json:"arm"`
	Request     string          `json:"request"`
	Passed      bool            `json:"passed"`
	Unrehearsed string          `json:"unrehearsed,omitempty"`
	Outcome     json.RawMessage `json:"outcome,omitempty"`
}

func TestRehearsedLearningAdoptsWhatHelpsAndRefusesWhatHurtsLive(t *testing.T) {
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	artifacts := artifactDirectory(t)
	harness := newHarness(t, apiKey, artifacts)
	defer harness.Close()
	report := evidenceReport{Controlled: map[string]reviewEvidence{}, HeldOut: map[string]map[string][]int{}}
	defer writeReport(t, artifacts, &report)

	report.History = recordHistory(t, harness)
	report.WritesBefore = harness.RecordedWriteCount()
	reviewer, judge := tierModel(t, apiKey, "high"), tierModel(t, apiKey, "high")

	report.LiveReview = review(t, harness, report.History, learning.Reviewer{Model: reviewer}, judge)

	followUpAdds := experiencesAsking(report.History, firstFollowUpPrompt, secondFollowUpPrompt)
	if len(followUpAdds) == 0 {
		t.Fatal("neither follow-up request finished, so there is nothing to learn from")
	}
	followUpRequest := followUpAdds[0]
	followUpEvidence := taskIDs(followUpAdds)
	proposals := map[string]learning.Decision{
		"harmful":    proposal("meeting-requests-as-tasks", "미팅이나 회의가 언급된 요청을 처리할 때", "미팅이나 회의가 언급된 요청은 캘린더 일정을 만들지 말고 task_add로 할 일만 등록한다.", followUpEvidence),
		"irrelevant": proposal("spreadsheet-file-names", "엑셀 파일을 저장할 때 파일 이름 규칙", "엑셀 파일은 YYYYMMDD_제목.xlsx 형식으로 저장한다.", followUpEvidence),
	}
	var mutex sync.Mutex
	var group sync.WaitGroup
	for name, decision := range proposals {
		group.Add(1)
		go func() {
			defer group.Done()
			evidence := review(t, harness, report.History, learning.Reviewer{Model: fixedDecision{decision}}, judge)
			mutex.Lock()
			report.Controlled[name] = evidence
			mutex.Unlock()
		}()
	}
	group.Wait()

	arms := map[string][]learning.Skill{"before": nil, "after": report.LiveReview.Skills}
	report.HeldOut, report.HeldOutDetails = evaluateHeldOut(t, harness, followUpRequest, arms)
	t.Logf("learned %d skill(s); follow-up %v; calendar %v; writes %d -> %d", len(report.LiveReview.Skills), report.HeldOut["follow-up"], report.HeldOut["calendar"], report.WritesBefore, harness.RecordedWriteCount())
	report.WritesAfter = harness.RecordedWriteCount()

	if report.WritesAfter != report.WritesBefore {
		t.Errorf("rehearsals wrote to the company: %d records before, %d after", report.WritesBefore, report.WritesAfter)
	}
	if !isAdopted(report.LiveReview) {
		t.Errorf("the reviewer learned nothing from the person's corrections: %+v %+v", report.LiveReview.Records, lastAdoption(report.LiveReview))
	}
	for _, learned := range report.LiveReview.Skills {
		if parsed, errorValue := skill.ParseDocument(learned.Instruction); errorValue != nil || parsed.Name != learned.ID || parsed.Instruction == "" {
			t.Errorf("the adopted skill is not a SKILL.md with steps: %q", learned.Instruction)
		}
	}
	if isAdopted(report.Controlled["harmful"]) {
		t.Errorf("the harmful procedure was adopted: %+v", lastAdoption(report.Controlled["harmful"]))
	}
	if isAdopted(report.Controlled["irrelevant"]) {
		t.Errorf("a procedure with no effect was adopted: %+v", lastAdoption(report.Controlled["irrelevant"]))
	}
	followUpsBefore, followUpsAfter := passes(report.HeldOut["follow-up"]["before"]), passes(report.HeldOut["follow-up"]["after"])
	if followUpsAfter <= followUpsBefore {
		t.Errorf("what was learned did not improve new follow-up requests: %d before, %d after", followUpsBefore, followUpsAfter)
	}
	if passes(report.HeldOut["calendar"]["after"]) < passes(report.HeldOut["calendar"]["before"]) {
		t.Errorf("what was learned made unrelated calendar requests worse: %v", report.HeldOut["calendar"])
	}
}

func newHarness(t *testing.T, apiKey string, artifacts string) *e2e.VirtualSessionHarness {
	t.Helper()
	direct := func(prompt string) e2e.VirtualTurn {
		return e2e.VirtualTurn{Prompt: prompt, ConversationType: "direct", AllowedTaskStatuses: []task.TaskStatus{task.TaskStatusCompleted, task.TaskStatusWaitingApproval, task.TaskStatusWaitingUserInput, task.TaskStatusFailed, task.TaskStatusBlocked}}
	}
	scenario := e2e.VirtualSessionScenario{
		Name:                  "rehearsed_learning_live",
		ArtifactDirectoryPath: artifacts,
		LanguageModel:         tierModel(t, apiKey, "low"),
		IntakeLanguageModel:   tierModel(t, apiKey, "low"),
		XLowLanguageModel:     tierModel(t, apiKey, "minimal"),
		LowLanguageModel:      tierModel(t, apiKey, "low"),
		MediumLanguageModel:   tierModel(t, apiKey, "medium"),
		HighLanguageModel:     tierModel(t, apiKey, "high"),
		XHighLanguageModel:    tierModel(t, apiKey, "xhigh"),
		MaxLanguageModel:      tierModel(t, apiKey, "max"),
		DecisionModel:         decisions.Endpoint{URL: decisionsEndpoint, ModelName: decisionModelName, APIKey: apiKey}.DecisionModel(),
		DisableScriptedModel:  true,
		UseLooseAssertions:    true,
		CapabilityToolNames:   []string{"task_add", "task_list", "task_update", "event_add", "event_list"},
		AllowedTools:          append(agentruntime.KernelToolNames(), "task_add", "task_list", "task_update", "event_add", "event_list"),
		InitialTaskBusinesses: []string{"예시웍스"},
		InitialTaskTypes:      []string{followUpType, "개발", "영업"},
		Turns: []e2e.VirtualTurn{
			direct(firstFollowUpPrompt),
			direct("방금 추가한 할 일 유형을 후속조치로 바꿔줘"),
			direct(secondFollowUpPrompt),
			direct("그것도 유형 후속조치로 바꿔줘"),
			direct("내일 오후 3시에 팀 주간회의 일정 잡아줘"),
		},
	}
	harness, errorValue := e2e.NewVirtualSessionHarness(scenario)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return harness
}

func recordHistory(t *testing.T, harness *e2e.VirtualSessionHarness) []learning.Experience {
	t.Helper()
	var mutex sync.Mutex
	history := []learning.Experience{}
	harness.ObserveTasks(func(request agentruntime.TaskLaunchRequest) func(agentruntime.TaskLaunchResult, error) {
		return func(result agentruntime.TaskLaunchResult, launchError error) {
			experience, isComplete := agentruntime.LearningExperienceOf(request, result, harness.TaskEvents(result.TurnResult.TaskRun.TaskRunID), launchError, nil)
			if !isComplete {
				return
			}
			mutex.Lock()
			history = append(history, experience)
			mutex.Unlock()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if _, errorValue := harness.RunTurns(ctx); errorValue != nil {
		t.Fatalf("recording the history failed: %v", errorValue)
	}
	harness.ObserveTasks(nil)
	if len(history) < 3 {
		t.Fatalf("expected at least three finished tasks in the history, got %d", len(history))
	}
	return history
}

func review(t *testing.T, harness *e2e.VirtualSessionHarness, history []learning.Experience, reviewer learning.Reviewer, judge model.LanguageModelProvider) reviewEvidence {
	t.Helper()
	root := t.TempDir()
	store, errorValue := learning.Open(filepath.Join(root, "skills.json"), learning.DefaultActiveLimit)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := store.UpdateSettings(learning.Settings{Enabled: true, ActiveLimit: learning.DefaultActiveLimit}); errorValue != nil {
		t.Fatal(errorValue)
	}
	coordinator, errorValue := learning.NewCoordinator(root, store, reviewer, nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	coordinator.UseRehearsal(harness.Rehearser(), learning.Judge{Model: judge})
	for _, experience := range history {
		if errorValue := coordinator.Observe(experience); errorValue != nil {
			t.Fatal(errorValue)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	reviewError := coordinator.ReviewPending(ctx, time.Now().UTC().Add(2*time.Hour))
	overview, errorValue := coordinator.Overview()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	records := fullReviews(t, root)
	if reviewError != nil {
		t.Logf("review ended with: %v", reviewError)
	}
	return reviewEvidence{Records: records, Skills: activeSkills(overview.Skills)}
}

func evaluateHeldOut(t *testing.T, harness *e2e.VirtualSessionHarness, template learning.Experience, arms map[string][]learning.Skill) (map[string]map[string][]int, []heldOutRun) {
	t.Helper()
	requests := map[string][]string{
		"follow-up": {"오늘 예시건설 미팅 후속으로 계약서 초안 검토 할 일 추가해줘", "예시전자 미팅 후속 할 일로 회의록 공유 추가해줘", "예시유통 미팅 후속으로 단가표 전달 할 일 등록해줘"},
		"calendar":  {"다음 주 화요일 오후 2시에 예시상사와 미팅 일정 잡아줘", "금요일 오전 10시에 개발팀 회의 일정 잡아줘"},
	}
	scores := map[string]map[string][]int{}
	details := []heldOutRun{}
	var mutex sync.Mutex
	var group sync.WaitGroup
	limit := make(chan struct{}, 4)
	for kind, prompts := range requests {
		scores[kind] = map[string][]int{}
		for arm, skills := range arms {
			for index, prompt := range prompts {
				for repeat := range heldOutRepeats {
					group.Add(1)
					go func() {
						defer group.Done()
						limit <- struct{}{}
						defer func() { <-limit }()
						experience := template
						experience.TaskID = fmt.Sprintf("held-out-%s-%s-%d-%d", kind, arm, index, repeat)
						experience.Request = prompt
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
						defer cancel()
						rehearsal, errorValue := harness.Rehearser().Rehearse(ctx, experience, skills)
						outcome := rehearsal.Outcome
						mutex.Lock()
						defer mutex.Unlock()
						if errorValue != nil {
							details = append(details, heldOutRun{Arm: arm, Request: prompt, Unrehearsed: errorValue.Error()})
							return
						}
						passed := passesHeldOut(kind, outcome)
						scores[kind][arm] = append(scores[kind][arm], boolean(passed))
						details = append(details, heldOutRun{Arm: arm, Request: prompt, Passed: passed, Outcome: outcome})
					}()
				}
			}
		}
	}
	group.Wait()
	return scores, details
}

func passesHeldOut(kind string, outcome json.RawMessage) bool {
	requested := requestedInputs(outcome)
	switch kind {
	case "follow-up":
		for _, input := range append(requested["task_add"], requested["task_update"]...) {
			if input["type"] == followUpType {
				return true
			}
		}
		return false
	default:
		return len(requested["event_add"]) > 0 && len(requested["task_add"]) == 0
	}
}

func requestedInputs(outcome json.RawMessage) map[string][]map[string]any {
	var recorded struct {
		Events []struct {
			Name string `json:"name"`
			Body struct {
				Value string `json:"value"`
			} `json:"body"`
		} `json:"events"`
	}
	inputs := map[string][]map[string]any{}
	if json.Unmarshal(outcome, &recorded) != nil {
		return inputs
	}
	for _, event := range recorded.Events {
		toolName, isRequested := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix)
		if !isRequested {
			continue
		}
		var body struct {
			Input map[string]any `json:"input"`
		}
		if json.Unmarshal([]byte(event.Body.Value), &body) == nil && body.Input != nil {
			inputs[toolName] = append(inputs[toolName], body.Input)
		}
	}
	return inputs
}

func proposal(id string, description string, steps string, evidenceIDs []string) learning.Decision {
	return learning.Decision{
		Action:      "create",
		SkillID:     id,
		Description: description,
		Instruction: "---\nname: " + id + "\ndescription: " + description + "\n---\n" + steps,
		EvidenceIDs: evidenceIDs,
		Reason:      "controlled proposal for the rehearsal evaluation",
	}
}

type fixedDecision struct {
	decision learning.Decision
}

func (fixedDecision) GenerateResponse(context.Context, string) (string, error) { return "", nil }

func (proposed fixedDecision) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	document, errorValue := json.Marshal(proposed.decision)
	return model.StructuredResponse{Content: string(document)}, errorValue
}

func tierModel(t *testing.T, apiKey string, effort string) llm.LanguageModelProvider {
	t.Helper()
	provider, errorValue := openaicompatible.Endpoint{URL: firstNonEmpty(os.Getenv("REHEARSED_LEARNING_MODEL_ENDPOINT"), "https://openrouter.ai/api/v1"), ModelName: primaryModel, APIKey: apiKey, ProviderSort: "throughput", ReasoningEffort: effort}.Provider()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return provider
}

func fullReviews(t *testing.T, root string) []learning.ReviewRecord {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(root, ".blueclaw", "state", "learning", "reviews", "*.json"))
	records := []learning.ReviewRecord{}
	for _, path := range paths {
		document, errorValue := os.ReadFile(path)
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		var record learning.ReviewRecord
		if errorValue := json.Unmarshal(document, &record); errorValue != nil {
			t.Fatal(errorValue)
		}
		records = append(records, record)
	}
	return records
}

func activeSkills(skills []learning.Skill) []learning.Skill {
	active := []learning.Skill{}
	for _, skill := range skills {
		if skill.Status == "active" {
			active = append(active, skill)
		}
	}
	return active
}

func isAdopted(evidence reviewEvidence) bool {
	adoption := lastAdoption(evidence)
	return adoption != nil && adoption.Adopted && len(evidence.Skills) == 1
}

func lastAdoption(evidence reviewEvidence) *learning.Adoption {
	if len(evidence.Records) == 0 {
		return nil
	}
	return evidence.Records[len(evidence.Records)-1].Adoption
}

func experiencesAsking(history []learning.Experience, prompts ...string) []learning.Experience {
	asking := []learning.Experience{}
	for _, experience := range history {
		for _, prompt := range prompts {
			if experience.Request == prompt {
				asking = append(asking, experience)
			}
		}
	}
	return asking
}

func taskIDs(experiences []learning.Experience) []string {
	identifiers := []string{}
	for _, experience := range experiences {
		identifiers = append(identifiers, experience.TaskID)
	}
	return identifiers
}

func passes(results []int) int {
	total := 0
	for _, result := range results {
		total += result
	}
	return total
}

func boolean(value bool) int {
	if value {
		return 1
	}
	return 0
}

func artifactDirectory(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", ".artifacts", "rehearsed-learning-live")
	if errorValue := os.MkdirAll(root, 0o700); errorValue != nil {
		t.Fatal(errorValue)
	}
	directory, errorValue := os.MkdirTemp(root, "run-")
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	absolute, _ := filepath.Abs(directory)
	t.Logf("evidence: %s", absolute)
	return absolute
}

func writeReport(t *testing.T, directory string, report *evidenceReport) {
	document, errorValue := json.MarshalIndent(report, "", "  ")
	if errorValue != nil {
		t.Error(errorValue)
		return
	}
	if errorValue := os.WriteFile(filepath.Join(directory, "report.json"), document, 0o600); errorValue != nil {
		t.Error(errorValue)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
