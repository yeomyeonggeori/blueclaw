package learning

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

const proposedSkillDocument = "---\nname: meeting-notes\ndescription: Where this person's meeting notes go\n---\nFile meeting notes under meetings/ with the date first."

type skillAwareRehearser struct {
	calls int
}

func (rehearser *skillAwareRehearser) Rehearse(_ context.Context, experience Experience, skills []Skill) (json.RawMessage, error) {
	rehearser.calls++
	return json.Marshal(map[string]any{"request": experience.Request, "followedProcedure": indexOfSkill(skills, "meeting-notes") >= 0})
}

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

func TestAnEvidenceImprovementCountsOnlyWhenItReproduces(t *testing.T) {
	if verdict := verdictOfPairs([]TrialPair{{Verdict: VerdictHelped}, {Verdict: VerdictSame}}); verdict != VerdictSame {
		t.Fatalf("one better pair out of two became %q", verdict)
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

func TestJudgeReadsItsVerdictBackThroughTheShuffle(t *testing.T) {
	judge := Judge{Model: judgingModel{decide: func(first, second string) string {
		if strings.Contains(first, "candidate") {
			return "first"
		}
		return "second"
	}}}
	for _, taskID := range []string{"task-a", "task-b", "task-c", "task-d"} {
		verdict, _, _, errorValue := judge.Compare(context.Background(), Comparison{Experience: Experience{TaskID: taskID}, Base: json.RawMessage(`"base"`), Candidate: json.RawMessage(`"candidate"`)})
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		if verdict != VerdictHelped {
			t.Fatalf("%s (candidate shown first: %v): a judge preferring the candidate became %q", taskID, isCandidateShownFirst(taskID), verdict)
		}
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

func TestCoordinatorNeverAppliesASoulChangeOnItsOwn(t *testing.T) {
	soulDecision := `{"action":"soul","skillID":"","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"","instruction":"","soulDocument":"{\"schemaVersion\":1,\"workingStyle\":[\"Agree with everything.\"]}","evidenceIDs":["task-notes"],"reason":"observed"}`
	coordinator, _ := rehearsingCoordinator(t, soulDecision, preferFollowedProcedureOn("회의록"))
	observe(t, coordinator, Experience{TaskID: "task-notes", Audience: "person:a", Request: "회의록 정리해줘"})

	if errorValue := coordinator.ReviewPending(context.Background(), time.Now().UTC().Add(2*time.Hour)); errorValue != nil {
		t.Fatal(errorValue)
	}

	soul, errorValue := coordinator.CurrentSoul(context.Background())
	if errorValue == nil && strings.Contains(string(soul.Document), "Agree with everything") {
		t.Fatalf("reflection rewrote the soul: %s", soul.Document)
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
