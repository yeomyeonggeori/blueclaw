package learning

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const proposedSkillDocument = "---\nname: meeting-notes\ndescription: Where this person's meeting notes go\n---\nFile meeting notes under meetings/ with the date first."

type skillAwareRehearser struct {
	reachesBeyondNotes func(experience Experience) bool
}

func (rehearser *skillAwareRehearser) Rehearse(_ context.Context, experience Experience, skills []Skill) (Rehearsal, error) {
	reaches := strings.Contains(experience.Request, "회의록") || (rehearser.reachesBeyondNotes != nil && rehearser.reachesBeyondNotes(experience))
	followed := reaches && indexOfSkill(skills, "meeting-notes") >= 0
	outcome, errorValue := json.Marshal(map[string]any{"request": experience.Request, "followedProcedure": followed})
	modelCalls := []agentcontract.LLMCallRecord{{Kind: "structured"}}
	if !followed {
		return Rehearsal{Outcome: outcome, ModelCalls: modelCalls}, errorValue
	}
	return Rehearsal{Outcome: outcome, Reached: []string{"meeting-notes"}, ModelCalls: modelCalls}, errorValue
}

func reachingCalendarToo(Experience) bool { return true }

type judgingModel struct {
	decide func(first, second string) string
}

func (judgingModel) GenerateResponse(context.Context, string) (string, error) { return "", nil }

func (judge judgingModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	var payload struct {
		Request string          `json:"request"`
		First   json.RawMessage `json:"first"`
		Second  json.RawMessage `json:"second"`
	}
	if errorValue := json.Unmarshal([]byte(request.Messages[1].Content), &payload); errorValue != nil {
		return model.StructuredResponse{}, errorValue
	}
	better := judge.decide(payload.Request+string(payload.First), payload.Request+string(payload.Second))
	return model.StructuredResponse{Content: `{"better":"` + better + `","reason":"synthetic"}`}, nil
}

func preferFollowedProcedureOn(requestFragment string) judgingModel {
	return judgingModel{decide: func(first, second string) string {
		if !strings.Contains(first, requestFragment) {
			return "neither"
		}
		switch {
		case strings.Contains(first, `"followedProcedure":true`):
			return "first"
		case strings.Contains(second, `"followedProcedure":true`):
			return "second"
		}
		return "neither"
	}}
}

func TestAdoptionNeedsAnEvidenceRehearsalThatWentBetter(t *testing.T) {
	adoption := adoptionOf("create", []Trial{{Role: TrialRoleEvidence, Verdict: VerdictSame}, {Role: TrialRoleRegression, Verdict: VerdictHelped}})

	if adoption.Adopted {
		t.Fatalf("adopted a change whose evidence rehearsals showed no difference: %+v", adoption)
	}
}

func TestAdoptionRefusesAChangeThatMadeAnyRehearsalWorse(t *testing.T) {
	adoption := adoptionOf("create", []Trial{{Role: TrialRoleEvidence, Verdict: VerdictHelped}, {Role: TrialRoleRegression, Verdict: VerdictHurt}})

	if adoption.Adopted {
		t.Fatalf("adopted a change that made a rehearsal worse: %+v", adoption)
	}
}

func TestAdoptionRefusesAChangeThatCouldNotBeRehearsed(t *testing.T) {
	adoption := adoptionOf("create", []Trial{{Role: TrialRoleEvidence, Verdict: VerdictHelped}, {Role: TrialRoleRegression, Verdict: VerdictUnrehearsed}})

	if adoption.Adopted {
		t.Fatalf("adopted a change with an unrehearsed trial: %+v", adoption)
	}
}

func TestAdoptionRetiresASkillWhoseAbsenceChangedNothing(t *testing.T) {
	adoption := adoptionOf("retire", []Trial{{Role: TrialRoleEvidence, Verdict: VerdictSame}})

	if !adoption.Adopted {
		t.Fatalf("kept a skill whose removal changed no rehearsal: %+v", adoption)
	}
}

func TestAVerdictNeedsBothSidesToAgree(t *testing.T) {
	cases := []struct {
		pairs []TrialPair
		want  string
	}{
		{[]TrialPair{{Reached: true, Verdict: VerdictHelped}, {Reached: true, Verdict: VerdictHelped}}, VerdictHelped},
		{[]TrialPair{{Reached: true, Verdict: VerdictHelped}, {Reached: true, Verdict: VerdictHurt}}, VerdictSame},
		{[]TrialPair{{Reached: true, Verdict: VerdictHelped}, {Reached: true, Verdict: VerdictSame}}, VerdictSame},
		{[]TrialPair{{Reached: true, Verdict: VerdictHurt}, {Reached: true, Verdict: VerdictSame}}, VerdictSame},
		{[]TrialPair{{Reached: true, Verdict: VerdictHelped}, {Reached: false, Verdict: VerdictSame}}, VerdictSame},
		{[]TrialPair{{Reached: true, Verdict: VerdictHurt}, {Reached: true, Verdict: VerdictHurt}}, VerdictHurt},
		{[]TrialPair{{Reached: true, Verdict: VerdictHurt}, {Reached: false, Verdict: VerdictSame}}, VerdictHurt},
	}
	for _, testCase := range cases {
		if verdict := verdictOfPairs(testCase.pairs); verdict != testCase.want {
			t.Errorf("%+v became %q, want %q", testCase.pairs, verdict, testCase.want)
		}
	}
}

func TestAPairTheChangedSkillNeverReachedIsNotJudged(t *testing.T) {
	judgeThatMustNotSeeTheCalendar := judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "일정") {
			t.Error("a pair the skill never reached was handed to the judge")
		}
		return preferFollowedProcedureOn("회의록").decide(first, second)
	}}
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), judgeThatMustNotSeeTheCalendar)
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"}, Experience{TaskID: "task-calendar", Audience: "person:a", Request: "내일 일정 알려줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if skills := store.List("person:a", false); len(skills) != 1 {
		t.Fatalf("expected adoption, got %+v", skills)
	}
}

func TestCoordinatorAdoptsDespiteAWorseRehearsalThatDidNotReproduce(t *testing.T) {
	calendarJudged := 0
	worseOnceOnCalendar := judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "일정") {
			calendarJudged++
			if calendarJudged == 1 {
				if strings.Contains(first, `"followedProcedure":true`) {
					return "second"
				}
				return "first"
			}
			return "neither"
		}
		return preferFollowedProcedureOn("회의록").decide(first, second)
	}}
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), worseOnceOnCalendar)
	coordinator.UseRehearsal(&skillAwareRehearser{reachesBeyondNotes: reachingCalendarToo}, Judge{Model: worseOnceOnCalendar})
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"}, Experience{TaskID: "task-calendar", Audience: "person:a", Request: "내일 일정 알려줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if skills := store.List("person:a", false); len(skills) != 1 {
		t.Fatalf("a single unreproduced worse rehearsal blocked the change: %+v", skills)
	}
}

func TestCoordinatorRefusesAnImprovementThatAppearedOnlyOnce(t *testing.T) {
	judged := 0
	luckyOnce := judgingModel{decide: func(first, second string) string {
		judged++
		if judged > 1 {
			return "neither"
		}
		return preferFollowedProcedureOn("회의록").decide(first, second)
	}}
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), luckyOnce)
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if skills := store.List("person:a", true); len(skills) != 0 {
		t.Fatalf("a single lucky rehearsal adopted a change: %+v", skills)
	}
}

func TestObserveLinksARequestToThePersonsPreviousOneInTheSameConversation(t *testing.T) {
	coordinator, _ := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), preferFollowedProcedureOn("회의록"))
	start := time.Now().UTC()
	at := func(minutes int, taskID string, audience string, conversationID string) Experience {
		return Experience{TaskID: taskID, Audience: audience, RecordedAt: start.Add(time.Duration(minutes) * time.Minute), Origin: Origin{ConversationID: conversationID}}
	}
	observe(t, coordinator, at(-10, "older", "person:a", "dm-a"), at(0, "first", "person:a", "dm-a"), at(1, "elsewhere", "person:a", "channel"), at(2, "someone-else", "person:b", "dm-a"), at(3, "correction", "person:a", "dm-a"), at(4, "scheduled", "person:a", ""), at(5, "scheduled-again", "person:a", ""), Experience{TaskID: "other-messenger", Audience: "person:a", RecordedAt: start.Add(6 * time.Minute), Origin: Origin{ConversationID: "dm-a", Platform: "slack"}})

	followed := map[string]string{}
	for _, experience := range coordinator.state.Pending {
		followed[experience.TaskID] = experience.Follows
	}
	if followed["correction"] != "first" || followed["first"] != "older" || followed["someone-else"] != "" || followed["scheduled-again"] != "" || followed["other-messenger"] != "" {
		t.Fatalf("links = %v", followed)
	}
}

func TestJudgeReadsItsVerdictBackThroughTheShuffle(t *testing.T) {
	judge := Judge{Model: judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "candidate") {
			return "first"
		}
		return "second"
	}}}
	for _, candidateFirst := range []bool{false, true} {
		verdict, _, _, errorValue := judge.Compare(context.Background(), Comparison{Experience: Experience{TaskID: "task-a"}, Base: json.RawMessage(`"base"`), Candidate: json.RawMessage(`"candidate"`), CandidateFirst: candidateFirst})
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		if verdict != VerdictHelped {
			t.Fatalf("candidate shown first %v: a judge preferring the candidate became %q", candidateFirst, verdict)
		}
	}
}

func TestConfirmationPairsShowTheCandidateOnAlternateSides(t *testing.T) {
	sides := []string{}
	recordingSide := judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "회의록") {
			if strings.Contains(first, `"followedProcedure":true`) {
				sides = append(sides, "first")
				return "first"
			}
			sides = append(sides, "second")
			return "second"
		}
		return "neither"
	}}
	coordinator, _ := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), recordingSide)
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if strings.Join(sides, ",") != "second,first" {
		t.Fatalf("the candidate was shown on sides %v; a position-biased judge would reproduce itself", sides)
	}
}

func TestPlanTrialsRehearsesTheCitedEvidenceAndOtherRequestsOfTheSamePerson(t *testing.T) {
	batch := []Experience{{TaskID: "cited", Audience: "person:a"}, {TaskID: "uncited", Audience: "person:a"}}
	recent := []Experience{{TaskID: "old", Audience: "person:a"}, {TaskID: "someone-else", Audience: "person:b"}}

	planned := planTrials(Decision{EvidenceIDs: []string{"cited"}}, batch, recent)

	got := []string{}
	for _, trial := range planned {
		got = append(got, trial.role+":"+trial.experience.TaskID)
	}
	if strings.Join(got, ",") != "evidence:cited,regression:uncited,regression:old" {
		t.Fatalf("planned %v", got)
	}
}

func TestCoordinatorAdoptsAChangeOnlyWhenItsRehearsalWentBetter(t *testing.T) {
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), preferFollowedProcedureOn("회의록"))
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"}, Experience{TaskID: "task-calendar", Audience: "person:a", Request: "내일 일정 알려줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	skills := store.List("person:a", false)
	if len(skills) != 1 || skills[0].Verification != VerificationRehearsed {
		t.Fatalf("expected the rehearsed skill to be adopted, got %+v", skills)
	}
}

type sideCallingRehearser struct {
	skillAwareRehearser
	sideModel model.LanguageModelProvider
}

func (rehearser *sideCallingRehearser) Rehearse(ctx context.Context, experience Experience, skills []Skill) (Rehearsal, error) {
	if _, errorValue := rehearser.sideModel.GenerateResponse(ctx, "word the failure"); errorValue != nil {
		return Rehearsal{}, errorValue
	}
	return rehearser.skillAwareRehearser.Rehearse(ctx, experience, skills)
}

func TestEveryModelCallOfAReviewIsRecordedOnTheTaskItServed(t *testing.T) {
	tasklessCalls := 0
	recordedWithoutATask := func(languageModel model.LanguageModelProvider) model.LanguageModelProvider {
		return agentcontract.ObserveLanguageModel(languageModel, func(agentcontract.LLMCallRecord) { tasklessCalls++ })
	}
	coordinator, _ := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), preferFollowedProcedureOn("회의록"))
	coordinator.reviewer.Model = recordedWithoutATask(coordinator.reviewer.Model)
	coordinator.UseRehearsal(&sideCallingRehearser{sideModel: recordedWithoutATask(judgingModel{})}, Judge{Model: recordedWithoutATask(preferFollowedProcedureOn("회의록"))})
	recorded := map[string]bool{}
	coordinator.UseModelCallLedger(func(taskID string, record agentcontract.LLMCallRecord) {
		recorded[taskID+" "+record.Purpose+" "+record.Kind] = true
	})
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"}, Experience{TaskID: "task-calendar", Audience: "person:a", Request: "내일 일정 알려줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	served := slices.Sorted(maps.Keys(recorded))
	if strings.Join(served, ",") != "task-calendar learning.rehearsal structured,task-calendar learning.rehearsal text,task-calendar learning.review structured,task-notes learning.judgment structured,task-notes learning.rehearsal structured,task-notes learning.rehearsal text" || tasklessCalls != 0 {
		t.Fatalf("recorded %v, %d without a task", served, tasklessCalls)
	}
}

func TestCoordinatorKeepsEverythingWhenARehearsalGotWorse(t *testing.T) {
	worseOnCalendar := judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "일정") {
			if strings.Contains(first, `"followedProcedure":true`) {
				return "second"
			}
			return "first"
		}
		return preferFollowedProcedureOn("회의록").decide(first, second)
	}}
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), worseOnCalendar)
	coordinator.UseRehearsal(&skillAwareRehearser{reachesBeyondNotes: reachingCalendarToo}, Judge{Model: worseOnCalendar})
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"}, Experience{TaskID: "task-calendar", Audience: "person:a", Request: "내일 일정 알려줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if skills := store.List("person:a", true); len(skills) != 0 {
		t.Fatalf("a change that made a rehearsal worse was applied: %+v", skills)
	}
}

func TestCoordinatorWithoutARehearsalStageChangesNothing(t *testing.T) {
	coordinator, store := rehearsingCoordinator(t, createMeetingNotesDecision("task-notes"), preferFollowedProcedureOn("회의록"))
	coordinator.rehearser = nil
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	if skills := store.List("person:a", true); len(skills) != 0 {
		t.Fatalf("an unrehearsed change was applied: %+v", skills)
	}
}

func createMeetingNotesDecision(evidenceID string) string {
	decision, _ := json.Marshal(Decision{Action: "create", SkillID: "meeting-notes", Description: "Where this person's meeting notes go", Instruction: proposedSkillDocument, EvidenceIDs: []string{evidenceID}, Reason: "the person corrected the folder twice"})
	return string(decision)
}

func rehearsingCoordinator(t *testing.T, decision string, judge judgingModel) (*Coordinator, *Store) {
	t.Helper()
	root := t.TempDir()
	store, errorValue := Open(filepath.Join(root, "skills.json"), 20)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := store.UpdateSettings(Settings{Enabled: true, ActiveLimit: 20}); errorValue != nil {
		t.Fatal(errorValue)
	}
	coordinator, errorValue := NewCoordinator(root, store, Reviewer{Model: &syntheticReviewerModel{responses: []string{decision}}}, nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	coordinator.UseRehearsal(&skillAwareRehearser{}, Judge{Model: judge})
	return coordinator, store
}

func observe(t *testing.T, coordinator *Coordinator, experiences ...Experience) {
	t.Helper()
	for _, experience := range experiences {
		experience.Outcome = json.RawMessage(`{"status":"completed"}`)
		if errorValue := coordinator.Observe(experience); errorValue != nil {
			t.Fatal(errorValue)
		}
	}
}
