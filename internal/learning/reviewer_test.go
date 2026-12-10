package learning

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

type syntheticReviewerModel struct {
	responses []string
	calls     int
}

func (model *syntheticReviewerModel) GenerateResponse(context.Context, string) (string, error) {
	return "", nil
}
func (reviewModel *syntheticReviewerModel) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	response := reviewModel.responses[reviewModel.calls]
	reviewModel.calls++
	return model.StructuredResponse{Content: response}, nil
}

func TestReviewerKeepsWithoutMutationProposal(t *testing.T) {
	model := &syntheticReviewerModel{responses: []string{`{"action":"keep","skillID":"","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"","instruction":"","evidenceIDs":[],"reason":"no durable improvement"}`}}
	decision, traces, errorValue := (Reviewer{Model: model}).Review(context.Background(), ReviewInput{Experience: []Experience{{TaskID: "task-1", Audience: "company"}}})
	if errorValue != nil || decision.Action != "keep" || len(traces) != 1 || model.calls != 1 {
		t.Fatalf("unexpected keep review: %+v %v %d %d", decision, errorValue, len(traces), model.calls)
	}
}

func TestReviewerAsksAgainWhenItsAnswerCannotBeApplied(t *testing.T) {
	model := &syntheticReviewerModel{responses: []string{
		`{"action":"create","skillID":"","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"meeting follow-ups","instruction":"","evidenceIDs":["task-1"],"reason":"contrast"}`,
		`{"action":"create","skillID":"followups","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"meeting follow-ups","instruction":"---\nname: followups\ndescription: meeting follow-ups\n---\nSet the type.","evidenceIDs":["task-1"],"reason":"contrast"}`,
	}}

	decision, traces, errorValue := (Reviewer{Model: model}).Review(context.Background(), ReviewInput{Experience: []Experience{{TaskID: "task-1", Audience: "company"}}})

	if errorValue != nil || decision.SkillID != "followups" || len(traces) != 2 {
		t.Fatalf("expected the corrected answer, got %+v %v after %d calls", decision, errorValue, len(traces))
	}
}

func TestANewSkillTakesItsIDFromTheNameItsDocumentGivesIt(t *testing.T) {
	model := &syntheticReviewerModel{responses: []string{`{"action":"create","skillID":"","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"meeting follow-ups","instruction":"---\nname: followups\ndescription: meeting follow-ups\n---\nSet the type.","evidenceIDs":["task-1"],"reason":"contrast"}`}}

	decision, _, errorValue := (Reviewer{Model: model}).Review(context.Background(), ReviewInput{Experience: []Experience{{TaskID: "task-1", Audience: "company"}}})

	if errorValue != nil || decision.SkillID != "followups" || model.calls != 1 {
		t.Fatalf("expected the document's name as the ID on the first answer, got %+v %v after %d calls", decision, errorValue, model.calls)
	}
}

func TestAProposedSkillWithoutASkillDocumentIsSentBack(t *testing.T) {
	model := &syntheticReviewerModel{responses: []string{
		`{"action":"create","skillID":"followups","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"meeting follow-ups","instruction":"Return the following SKILL.md for a new skill.","evidenceIDs":["task-1"],"reason":"contrast"}`,
		`{"action":"create","skillID":"followups","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"meeting follow-ups","instruction":"---\nname: followups\ndescription: meeting follow-ups\n---\nSet the type.","evidenceIDs":["task-1"],"reason":"contrast"}`,
	}}

	decision, _, errorValue := (Reviewer{Model: model}).Review(context.Background(), ReviewInput{Experience: []Experience{{TaskID: "task-1", Audience: "company"}}})

	if errorValue != nil || model.calls != 2 || !strings.Contains(decision.Instruction, "Set the type.") {
		t.Fatalf("a skill without a document was accepted: %+v %v after %d calls", decision, errorValue, model.calls)
	}
}

func TestReviewerRejectsUnsupportedEvidenceProposal(t *testing.T) {
	model := &syntheticReviewerModel{responses: []string{`{"action":"create","skillID":"new","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"procedure","instruction":"---\nname: procedure\n---\nsteps","evidenceIDs":["invented"],"reason":"supported"}`, `{"action":"create","skillID":"new","expectedVersion":0,"replaceID":"","replaceVersion":0,"description":"procedure","instruction":"---\nname: procedure\n---\nsteps","evidenceIDs":["invented"],"reason":"supported"}`}}
	_, _, errorValue := (Reviewer{Model: model}).Review(context.Background(), ReviewInput{Experience: []Experience{{TaskID: "task-1", Audience: "company"}}})
	if errorValue == nil {
		t.Fatal("expected invented evidence to be rejected")
	}
}
