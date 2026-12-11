package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type Rehearser interface {
	Rehearse(ctx context.Context, experience Experience, skills []Skill) (Rehearsal, error)
}

type Rehearsal struct {
	Outcome    json.RawMessage
	Reached    []string
	ModelCalls []agentcontract.LLMCallRecord
}

const (
	TrialRoleEvidence   = "evidence"
	TrialRoleRegression = "regression"

	VerdictHelped      = "helped"
	VerdictHurt        = "hurt"
	VerdictSame        = "same"
	VerdictUnrehearsed = "unrehearsed"

	VerificationRehearsed = "rehearsed"

	maximumEvidenceTrials   = 2
	maximumRegressionTrials = 3
)

type Trial struct {
	TaskID  string      `json:"taskID"`
	Role    string      `json:"role"`
	Verdict string      `json:"verdict"`
	Pairs   []TrialPair `json:"pairs"`
}

type TrialPair struct {
	Reached   bool            `json:"reached"`
	Verdict   string          `json:"verdict"`
	Reason    string          `json:"reason"`
	Base      json.RawMessage `json:"base,omitempty"`
	Candidate json.RawMessage `json:"candidate,omitempty"`
}

type Adoption struct {
	Adopted bool    `json:"adopted"`
	Reason  string  `json:"reason"`
	Trials  []Trial `json:"trials,omitempty"`
}

type SkillTrial struct {
	TaskID  string `json:"taskID"`
	Role    string `json:"role"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

func skillTrialsOf(adoption Adoption) []SkillTrial {
	trials := make([]SkillTrial, 0, len(adoption.Trials))
	for _, trial := range adoption.Trials {
		reason := ""
		if len(trial.Pairs) > 0 {
			reason = trial.Pairs[len(trial.Pairs)-1].Reason
		}
		trials = append(trials, SkillTrial{TaskID: trial.TaskID, Role: trial.Role, Verdict: trial.Verdict, Reason: reason})
	}
	return trials
}

type plannedTrial struct {
	experience Experience
	role       string
}

func (planned plannedTrial) needsConfirmation(verdict string) bool {
	return verdict == VerdictHurt || (verdict == VerdictHelped && planned.role == TrialRoleEvidence)
}

func verdictOfPairs(pairs []TrialPair) string {
	if countPairs(pairs, VerdictUnrehearsed) > 0 {
		return VerdictUnrehearsed
	}
	if len(pairs) < 2 {
		return VerdictSame
	}
	first, confirmation := pairs[0], pairs[1]
	if !confirmation.Reached && first.Verdict == VerdictHurt {
		return VerdictHurt
	}
	if confirmation.Reached && confirmation.Verdict == first.Verdict {
		return first.Verdict
	}
	return VerdictSame
}

func changedSkillIDs(decision Decision) []string {
	if decision.Action == "replace" {
		return []string{decision.SkillID, decision.ReplaceID}
	}
	return []string{decision.SkillID}
}

func reachesAny(changed []string, rehearsals ...Rehearsal) bool {
	for _, rehearsal := range rehearsals {
		for _, id := range rehearsal.Reached {
			if containsString(changed, id) {
				return true
			}
		}
	}
	return false
}

func countPairs(pairs []TrialPair, verdict string) int {
	count := 0
	for _, pair := range pairs {
		if pair.Verdict == verdict {
			count++
		}
	}
	return count
}

func adoptionOf(action string, trials []Trial) Adoption {
	adoption := Adoption{Trials: trials}
	if len(trials) == 0 {
		adoption.Reason = "nothing was rehearsed"
		return adoption
	}
	if failed := countVerdicts(trials, "", VerdictHurt, VerdictUnrehearsed); failed > 0 {
		adoption.Reason = fmt.Sprintf("%d of %d rehearsals went worse or could not run", failed, len(trials))
		return adoption
	}
	if action == "retire" {
		adoption.Adopted = true
		adoption.Reason = fmt.Sprintf("none of %d rehearsals went worse without the skill", len(trials))
		return adoption
	}
	helped := countVerdicts(trials, TrialRoleEvidence, VerdictHelped)
	if helped == 0 {
		adoption.Reason = "no rehearsal of the evidence went better"
		return adoption
	}
	adoption.Adopted = true
	adoption.Reason = fmt.Sprintf("%d of %d evidence rehearsals went better and none of %d went worse", helped, countVerdicts(trials, TrialRoleEvidence), len(trials))
	return adoption
}

func countVerdicts(trials []Trial, role string, verdicts ...string) int {
	count := 0
	for _, trial := range trials {
		if role != "" && trial.Role != role {
			continue
		}
		if len(verdicts) == 0 || containsString(verdicts, trial.Verdict) {
			count++
		}
	}
	return count
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func planTrials(decision Decision, batch []Experience, recent []Experience) []plannedTrial {
	planned := []plannedTrial{}
	cited := map[string]bool{}
	for _, experience := range batch {
		if containsString(decision.EvidenceIDs, experience.TaskID) && countRole(planned, TrialRoleEvidence) < maximumEvidenceTrials {
			planned = append(planned, plannedTrial{experience: experience, role: TrialRoleEvidence})
			cited[experience.TaskID] = true
		}
	}
	for _, experience := range append(append([]Experience{}, batch...), newestFirst(recent)...) {
		if cited[experience.TaskID] || experience.Audience != batch[0].Audience || countRole(planned, TrialRoleRegression) >= maximumRegressionTrials {
			continue
		}
		planned = append(planned, plannedTrial{experience: experience, role: TrialRoleRegression})
		cited[experience.TaskID] = true
	}
	return planned
}

func countRole(planned []plannedTrial, role string) int {
	count := 0
	for _, trial := range planned {
		if trial.role == role {
			count++
		}
	}
	return count
}

func newestFirst(experiences []Experience) []Experience {
	reversed := make([]Experience, 0, len(experiences))
	for index := len(experiences) - 1; index >= 0; index-- {
		reversed = append(reversed, experiences[index])
	}
	return reversed
}

func skillsAfter(current []Skill, decision Decision, audience string) ([]Skill, error) {
	proposed := Skill{ID: decision.SkillID, Audience: audience, Description: decision.Description, Instruction: decision.Instruction, Status: "active", Verification: VerificationRehearsed}
	switch decision.Action {
	case "create":
		if indexOfSkill(current, decision.SkillID) >= 0 {
			return nil, errors.New("the proposed skill ID is already in use")
		}
		return withValidSkill(current, proposed)
	case "revise":
		if indexOfSkill(current, decision.SkillID) < 0 {
			return nil, errors.New("the skill to revise is not active")
		}
		return withValidSkill(withoutSkill(current, decision.SkillID), proposed)
	case "replace":
		if indexOfSkill(current, decision.ReplaceID) < 0 {
			return nil, errors.New("the skill to replace is not active")
		}
		return withValidSkill(withoutSkill(current, decision.ReplaceID), proposed)
	case "retire":
		if indexOfSkill(current, decision.SkillID) < 0 {
			return nil, errors.New("the skill to retire is not active")
		}
		return withoutSkill(current, decision.SkillID), nil
	default:
		return nil, errors.New("unsupported learning decision")
	}
}

func withValidSkill(skills []Skill, proposed Skill) ([]Skill, error) {
	if errorValue := validateSkillInstruction(proposed); errorValue != nil {
		return nil, errorValue
	}
	return append(append([]Skill{}, skills...), proposed), nil
}

func withoutSkill(skills []Skill, id string) []Skill {
	kept := []Skill{}
	for _, skill := range skills {
		if skill.ID != id {
			kept = append(kept, cloneSkill(skill))
		}
	}
	return kept
}

func indexOfSkill(skills []Skill, id string) int {
	for index, skill := range skills {
		if strings.TrimSpace(skill.ID) != "" && skill.ID == id {
			return index
		}
	}
	return -1
}
