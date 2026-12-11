package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/persona"
)

const (
	maxReviewEvidenceBytes   = 96 * 1024
	maximumRecentExperiences = 40
	maximumPastReviews       = 5
	reviewTimeout            = 20 * time.Minute
	followWindow             = 24 * time.Hour
)

type SoulRevision = persona.SoulRevision

type ReviewRecord struct {
	ID       string        `json:"id"`
	Audience string        `json:"audience"`
	Decision Decision      `json:"decision"`
	Adoption *Adoption     `json:"adoption,omitempty"`
	Traces   []ReviewTrace `json:"traces,omitempty"`
	Error    string        `json:"error,omitempty"`
}

type reflectionState struct {
	Pending      []Experience `json:"pending"`
	InFlight     []Experience `json:"inFlight,omitempty"`
	ReviewedIDs  []string     `json:"reviewedIDs"`
	Recent       []Experience `json:"recent,omitempty"`
	LastObserved time.Time    `json:"lastObserved"`
	LastReview   time.Time    `json:"lastReview"`
	ReviewDay    string       `json:"reviewDay"`
	DailyReviews int          `json:"dailyReviews"`
}

type Coordinator struct {
	mutex       sync.Mutex
	store       *Store
	reviewer    Reviewer
	rehearser   Rehearser
	judge       Judge
	modelCalls  ModelCallLedger
	root        string
	state       reflectionState
	tools       func() []string
	reviewing   bool
	activeTasks int
	Report      func(error)
}

func (coordinator *Coordinator) UseAvailableTools(tools func() []string) {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	coordinator.tools = tools
}

func (coordinator *Coordinator) UseRehearsal(rehearser Rehearser, judge Judge) {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	coordinator.rehearser = rehearser
	coordinator.judge = judge
}

func (coordinator *Coordinator) UseModelCallLedger(modelCalls ModelCallLedger) {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	coordinator.modelCalls = modelCalls
}

func (coordinator *Coordinator) IsEnabled() bool {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	return coordinator.store != nil && coordinator.store.Settings().Enabled
}

func (coordinator *Coordinator) BeginTask() func() {
	coordinator.mutex.Lock()
	coordinator.activeTasks++
	coordinator.mutex.Unlock()
	return func() {
		coordinator.mutex.Lock()
		coordinator.activeTasks--
		coordinator.state.LastObserved = time.Now().UTC()
		coordinator.mutex.Unlock()
	}
}

func NewCoordinator(root string, store *Store, reviewer Reviewer, tools func() []string) (*Coordinator, error) {
	coordinator := &Coordinator{root: root, store: store, reviewer: reviewer, tools: tools}
	document, errorValue := os.ReadFile(coordinator.statePath())
	if os.IsNotExist(errorValue) {
		return coordinator, nil
	}
	if errorValue != nil {
		return nil, errorValue
	}
	if errorValue := json.Unmarshal(document, &coordinator.state); errorValue != nil {
		return nil, errorValue
	}
	if len(coordinator.state.InFlight) > 0 {
		state := coordinator.state
		state.Pending = append(append([]Experience{}, state.InFlight...), state.Pending...)
		state.InFlight = nil
		if errorValue := coordinator.saveState(state); errorValue != nil {
			return nil, errorValue
		}
	}
	return coordinator, nil
}

func (coordinator *Coordinator) Observe(experience Experience) error {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	if experience.TaskID == "" || experience.Audience == "" || !json.Valid(experience.Outcome) {
		return errors.New("learning experience is incomplete")
	}
	for _, id := range coordinator.state.ReviewedIDs {
		if id == experience.TaskID {
			return nil
		}
	}
	for _, pending := range coordinator.state.Pending {
		if pending.TaskID == experience.TaskID {
			return nil
		}
	}
	if len(coordinator.state.Pending) >= 100 || len(experience.Request)+len(experience.Outcome) > 32768 {
		return errors.New("learning evidence budget reached")
	}
	state := coordinator.state
	experience.Follows = previousInConversation(append(append(append([]Experience{}, state.Recent...), state.InFlight...), state.Pending...), experience)
	state.Pending = append(append([]Experience{}, state.Pending...), experience)
	state.LastObserved = time.Now().UTC()
	return coordinator.saveState(state)
}

func previousInConversation(earlier []Experience, experience Experience) string {
	previous := Experience{}
	for _, candidate := range earlier {
		if experience.Origin.ConversationID == "" || candidate.Audience != experience.Audience || candidate.Origin.Platform != experience.Origin.Platform || candidate.Origin.ConversationID != experience.Origin.ConversationID {
			continue
		}
		if experience.RecordedAt.Sub(candidate.RecordedAt) > followWindow || candidate.RecordedAt.After(experience.RecordedAt) {
			continue
		}
		if previous.TaskID == "" || candidate.RecordedAt.After(previous.RecordedAt) {
			previous = candidate
		}
	}
	return previous.TaskID
}

func (coordinator *Coordinator) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if errorValue := coordinator.ReviewPending(ctx, now); errorValue != nil && coordinator.Report != nil {
				coordinator.Report(errorValue)
			}
		}
	}
}

func (coordinator *Coordinator) ReviewPending(ctx context.Context, now time.Time) error {
	batch, errorValue := coordinator.claimBatch(now)
	if errorValue != nil || len(batch) == 0 {
		return errorValue
	}
	defer func() { coordinator.mutex.Lock(); coordinator.reviewing = false; coordinator.mutex.Unlock() }()
	input := ReviewInput{Experience: batch, Skills: coordinator.store.List(batch[0].Audience, false), ActiveLimit: coordinator.store.Settings().ActiveLimit, History: coordinator.pastReviews(batch[0].Audience)}
	if coordinator.tools != nil {
		input.AvailableTools = coordinator.tools()
	}
	for _, experience := range batch {
		input.AvailableTools = append(input.AvailableTools, experience.Tools...)
	}
	reviewContext, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	newest := batch[len(batch)-1]
	decision, traces, reviewError := coordinator.reviewer.Review(coordinator.modelCallLedger().on(reviewContext, newest.TaskID, PurposeReview), input)
	record := ReviewRecord{ID: now.UTC().Format("20060102T150405.000000000"), Audience: batch[0].Audience, Decision: decision, Traces: traces}
	if reviewError == nil && decision.Action != "keep" {
		adoption, trialTraces := coordinator.rehearse(reviewContext, decision, input)
		record.Adoption = &adoption
		record.Traces = append(record.Traces, trialTraces...)
	}
	if reviewError == nil && record.Adoption != nil && record.Adoption.Adopted {
		if commitError := coordinator.commit(decision, input, *record.Adoption); commitError != nil {
			record.Adoption.Adopted = false
			record.Adoption.Reason = "the change helped in rehearsal but could not be kept: " + commitError.Error()
		}
	}
	if reviewError != nil {
		record.Error = reviewError.Error()
		_ = coordinator.requeueBatch(batch)
	}
	if errorValue := writePrivateJSON(filepath.Join(coordinator.directory(), "reviews", record.ID+".json"), record); errorValue != nil {
		return errorValue
	}
	if reviewError == nil {
		if errorValue := coordinator.completeBatch(batch); errorValue != nil {
			return errorValue
		}
	}
	return reviewError
}

func (coordinator *Coordinator) requeueBatch(batch []Experience) error {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	state := coordinator.state
	state.Pending = append(append([]Experience{}, batch...), state.Pending...)
	state.InFlight = nil
	return coordinator.saveState(state)
}

func (coordinator *Coordinator) completeBatch(batch []Experience) error {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	state := coordinator.state
	state.InFlight = nil
	state.ReviewedIDs = append([]string{}, state.ReviewedIDs...)
	for _, experience := range batch {
		state.ReviewedIDs = append(state.ReviewedIDs, experience.TaskID)
	}
	state.Recent = append(append([]Experience{}, state.Recent...), batch...)
	if len(state.Recent) > maximumRecentExperiences {
		state.Recent = state.Recent[len(state.Recent)-maximumRecentExperiences:]
	}
	if len(state.ReviewedIDs) > 2000 {
		state.ReviewedIDs = state.ReviewedIDs[len(state.ReviewedIDs)-2000:]
	}
	return coordinator.saveState(state)
}

func (coordinator *Coordinator) claimBatch(now time.Time) ([]Experience, error) {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	if coordinator.store == nil || !coordinator.store.Settings().Enabled {
		return nil, nil
	}
	if len(coordinator.state.InFlight) > 0 {
		return nil, nil
	}
	if coordinator.activeTasks > 0 || coordinator.reviewing || len(coordinator.state.Pending) == 0 {
		return nil, nil
	}
	if now.Sub(coordinator.state.LastObserved) < 5*time.Minute || now.Sub(coordinator.state.LastReview) < time.Hour {
		return nil, nil
	}
	state := coordinator.state
	day := now.UTC().Format("2006-01-02")
	if state.ReviewDay != day {
		state.ReviewDay = day
		state.DailyReviews = 0
	}
	if state.DailyReviews >= 3 {
		return nil, nil
	}
	audience := state.Pending[0].Audience
	batch := []Experience{}
	remaining := []Experience{}
	evidenceBytes := 0
	for _, experience := range state.Pending {
		serializedExperience, errorValue := json.Marshal(experience)
		if errorValue != nil {
			return nil, errorValue
		}
		if experience.Audience == audience && len(batch) < 20 && evidenceBytes+len(serializedExperience) <= maxReviewEvidenceBytes {
			batch = append(batch, experience)
			evidenceBytes += len(serializedExperience)
		} else {
			remaining = append(remaining, experience)
		}
	}
	if len(batch) == 0 {
		return nil, nil
	}
	state.Pending = remaining
	state.InFlight = append([]Experience{}, batch...)
	state.LastReview = now
	state.DailyReviews++
	if errorValue := coordinator.saveState(state); errorValue != nil {
		return nil, errorValue
	}
	coordinator.reviewing = true
	return batch, nil
}

func (coordinator *Coordinator) commit(decision Decision, input ReviewInput, adoption Adoption) error {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	if coordinator.store == nil || !coordinator.store.Settings().Enabled {
		return errors.New("learning was turned off during the review")
	}
	return coordinator.applyDecisionLocked(decision, input, adoption)
}

func (coordinator *Coordinator) applyDecisionLocked(decision Decision, input ReviewInput, adoption Adoption) error {
	skill := Skill{ID: decision.SkillID, Version: decision.ExpectedVersion, Audience: input.Experience[0].Audience, Description: decision.Description, Instruction: decision.Instruction, EvidenceIDs: decision.EvidenceIDs, Reason: decision.Reason, Verification: VerificationRehearsed, Status: "active", Trials: skillTrialsOf(adoption)}
	expectedVersion := decision.ExpectedVersion
	if decision.Action == "replace" {
		expectedVersion = decision.ReplaceVersion
	}
	_, errorValue := coordinator.store.ApplyDecision(StoreDecision{Action: decision.Action, Skill: skill, ID: decision.SkillID, ReplaceID: decision.ReplaceID, ExpectedVersion: expectedVersion})
	return errorValue
}

func (coordinator *Coordinator) CurrentSoul(context.Context) (SoulRevision, error) {
	history, errorValue := persona.ReadSoulHistory(coordinator.root)
	if errorValue != nil {
		return SoulRevision{}, errorValue
	}
	return history[len(history)-1], nil
}

func (coordinator *Coordinator) SoulHistory(context.Context) ([]SoulRevision, error) {
	return persona.ReadSoulHistory(coordinator.root)
}

func (coordinator *Coordinator) directory() string {
	return filepath.Join(coordinator.root, ".blueclaw", "state", "learning")
}
func (coordinator *Coordinator) statePath() string {
	return filepath.Join(coordinator.directory(), "reflection.json")
}

func (coordinator *Coordinator) saveState(state reflectionState) error {
	if errorValue := writePrivateJSON(coordinator.statePath(), state); errorValue != nil {
		return errorValue
	}
	coordinator.state = state
	return nil
}

func writePrivateJSON(path string, value interface{}) error {
	document, errorValue := json.Marshal(value)
	if errorValue != nil {
		return errorValue
	}
	if errorValue := os.MkdirAll(filepath.Dir(path), 0700); errorValue != nil {
		return errorValue
	}
	file, errorValue := os.CreateTemp(filepath.Dir(path), ".learning-*")
	if errorValue != nil {
		return errorValue
	}
	defer os.Remove(file.Name())
	if _, errorValue := file.Write(document); errorValue != nil {
		file.Close()
		return errorValue
	}
	if errorValue := file.Sync(); errorValue != nil {
		file.Close()
		return errorValue
	}
	if errorValue := file.Close(); errorValue != nil {
		return errorValue
	}
	return os.Rename(file.Name(), path)
}

type Overview struct {
	Settings         Settings       `json:"settings"`
	Skills           []Skill        `json:"skills"`
	SoulHistory      []SoulRevision `json:"soulHistory"`
	Reviews          []ReviewRecord `json:"reviews"`
	PendingCount     int            `json:"pendingCount"`
	ReviewedCount    int            `json:"reviewedCount"`
	LastReview       time.Time      `json:"lastReview"`
	LastObservedTask time.Time      `json:"lastObservedTask"`
}

func (coordinator *Coordinator) Overview() (Overview, error) {
	soulHistory, errorValue := persona.ReadSoulHistory(coordinator.root)
	if errorValue != nil {
		return Overview{}, errorValue
	}
	reviews, errorValue := coordinator.readReviews()
	if errorValue != nil {
		return Overview{}, errorValue
	}
	coordinator.mutex.Lock()
	state := coordinator.state
	coordinator.mutex.Unlock()
	return Overview{
		Settings:         coordinator.store.Settings(),
		Skills:           coordinator.store.ListEveryAudience(),
		SoulHistory:      soulHistory,
		Reviews:          reviews,
		PendingCount:     len(state.Pending) + len(state.InFlight),
		ReviewedCount:    len(state.ReviewedIDs),
		LastReview:       state.LastReview,
		LastObservedTask: state.LastObserved,
	}, nil
}

func (coordinator *Coordinator) readReviews() ([]ReviewRecord, error) {
	entries, errorValue := os.ReadDir(filepath.Join(coordinator.directory(), "reviews"))
	if os.IsNotExist(errorValue) {
		return []ReviewRecord{}, nil
	}
	if errorValue != nil {
		return nil, errorValue
	}
	reviews := []ReviewRecord{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		review, errorValue := readReviewWithoutTraces(filepath.Join(coordinator.directory(), "reviews", entry.Name()))
		if errorValue != nil {
			return nil, errorValue
		}
		reviews = append(reviews, review)
	}
	return reviews, nil
}

func readReviewWithoutTraces(path string) (ReviewRecord, error) {
	document, errorValue := os.ReadFile(path)
	if errorValue != nil {
		return ReviewRecord{}, errorValue
	}
	var review ReviewRecord
	if errorValue := json.Unmarshal(document, &review); errorValue != nil {
		return ReviewRecord{}, fmt.Errorf("learning review %s is invalid: %w", filepath.Base(path), errorValue)
	}
	review.Traces = nil
	if review.Adoption != nil {
		for trialIndex := range review.Adoption.Trials {
			for pairIndex := range review.Adoption.Trials[trialIndex].Pairs {
				review.Adoption.Trials[trialIndex].Pairs[pairIndex].Base = nil
				review.Adoption.Trials[trialIndex].Pairs[pairIndex].Candidate = nil
			}
		}
	}
	return review, nil
}

func (coordinator *Coordinator) modelCallLedger() ModelCallLedger {
	coordinator.mutex.Lock()
	defer coordinator.mutex.Unlock()
	return coordinator.modelCalls
}

type trialStage struct {
	rehearser  Rehearser
	judge      Judge
	modelCalls ModelCallLedger
}

func (stage trialStage) rehearse(ctx context.Context, experience Experience, skills []Skill) (Rehearsal, error) {
	rehearsal, errorValue := stage.rehearser.Rehearse(stage.modelCalls.on(ctx, experience.TaskID, PurposeRehearsal), experience, skills)
	stage.modelCalls.record(experience.TaskID, PurposeRehearsal, rehearsal.ModelCalls...)
	return rehearsal, errorValue
}

func (coordinator *Coordinator) rehearse(ctx context.Context, decision Decision, input ReviewInput) (Adoption, []ReviewTrace) {
	coordinator.mutex.Lock()
	stage := trialStage{rehearser: coordinator.rehearser, judge: coordinator.judge, modelCalls: coordinator.modelCalls}
	recent := append([]Experience{}, coordinator.state.Recent...)
	coordinator.mutex.Unlock()
	if stage.rehearser == nil {
		return Adoption{Reason: "no rehearsal stage is available to verify the change"}, nil
	}
	candidateSkills, errorValue := skillsAfter(input.Skills, decision, input.Experience[0].Audience)
	if errorValue != nil {
		return Adoption{Reason: errorValue.Error()}, nil
	}
	trials := []Trial{}
	traces := []ReviewTrace{}
	for _, planned := range planTrials(decision, input.Experience, recent) {
		trial, trace := runTrial(ctx, stage, planned, input, candidateSkills, changedSkillIDs(decision))
		trials = append(trials, trial)
		traces = append(traces, trace...)
		if trial.Verdict != VerdictHelped && trial.Verdict != VerdictSame {
			break
		}
	}
	return adoptionOf(decision.Action, trials), traces
}

func runTrial(ctx context.Context, stage trialStage, planned plannedTrial, input ReviewInput, candidateSkills []Skill, changed []string) (Trial, []ReviewTrace) {
	first, traces := runTrialPair(ctx, stage, planned.experience, input, candidateSkills, changed, 0)
	trial := Trial{TaskID: planned.experience.TaskID, Role: planned.role, Pairs: []TrialPair{first}}
	if first.Reached && planned.needsConfirmation(first.Verdict) {
		confirmation, confirmationTraces := runTrialPair(ctx, stage, planned.experience, input, candidateSkills, changed, 1)
		trial.Pairs = append(trial.Pairs, confirmation)
		traces = append(traces, confirmationTraces...)
	}
	trial.Verdict = verdictOfPairs(trial.Pairs)
	return trial, traces
}

func runTrialPair(ctx context.Context, stage trialStage, experience Experience, input ReviewInput, candidateSkills []Skill, changed []string, pairIndex int) (TrialPair, []ReviewTrace) {
	pair := TrialPair{Verdict: VerdictUnrehearsed}
	base, errorValue := stage.rehearse(ctx, experience, input.Skills)
	if errorValue != nil {
		pair.Reason = "the current skills could not be rehearsed: " + errorValue.Error()
		return pair, nil
	}
	pair.Base = base.Outcome
	candidate, errorValue := stage.rehearse(ctx, experience, candidateSkills)
	if errorValue != nil {
		pair.Reason = "the proposed skills could not be rehearsed: " + errorValue.Error()
		return pair, nil
	}
	pair.Candidate = candidate.Outcome
	pair.Reached = reachesAny(changed, base, candidate)
	if !pair.Reached {
		pair.Verdict, pair.Reason = VerdictSame, "the changed skill reached neither run, so any difference is not its doing"
		return pair, nil
	}
	verdict, reason, trace, errorValue := stage.judge.Compare(stage.modelCalls.on(ctx, experience.TaskID, PurposeJudgment), Comparison{Experience: experience, History: input.Experience, Base: base.Outcome, Candidate: candidate.Outcome, CandidateFirst: pairIndex%2 == 1})
	if errorValue != nil {
		pair.Reason = "the rehearsals could not be compared: " + errorValue.Error()
		return pair, []ReviewTrace{trace}
	}
	pair.Verdict, pair.Reason = verdict, reason
	return pair, []ReviewTrace{trace}
}

func (coordinator *Coordinator) pastReviews(audience string) []PastReview {
	reviews, errorValue := coordinator.readReviews()
	if errorValue != nil {
		return nil
	}
	past := []PastReview{}
	for _, review := range reviews {
		if review.Audience != audience || review.Adoption == nil {
			continue
		}
		past = append(past, PastReview{Action: review.Decision.Action, SkillID: review.Decision.SkillID, Reason: review.Decision.Reason, Adopted: review.Adoption.Adopted, Rehearsal: review.Adoption.Reason})
	}
	if len(past) > maximumPastReviews {
		past = past[len(past)-maximumPastReviews:]
	}
	return past
}
