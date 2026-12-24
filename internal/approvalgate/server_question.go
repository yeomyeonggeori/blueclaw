package approvalgate

import (
	"context"

	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/serverquestion"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

type serverQuestionKey struct{}

type askedByServer struct {
	serverName string
	form       serverquestion.Form
}

func WithServerQuestion(ctx context.Context, serverName string, form serverquestion.Form) context.Context {
	return context.WithValue(ctx, serverQuestionKey{}, askedByServer{serverName: serverName, form: form})
}

func serverQuestion(ctx context.Context) (ApprovalTargetResolution, string, bool) {
	asked, isAsked := ctx.Value(serverQuestionKey{}).(askedByServer)
	if !isAsked {
		return ApprovalTargetResolution{}, "", false
	}
	question := asked.form.Question()
	return ApprovalTargetResolution{Choices: asked.form.Choices(), ServerQuestion: &question}, asked.form.Text(asked.serverName), true
}

func AnswerToServer(taskEvents []agentcontract.TaskEvent, holdID string) (mcp.Answer, error) {
	hold, isHeld := holdByID(holdrecord.Holds(taskEvents), holdID)
	if !isHeld || hold.Call.ServerQuestion == nil {
		return mcp.Answer{}, nil
	}
	form, errorValue := serverquestion.Read(*hold.Call.ServerQuestion)
	if errorValue != nil {
		return mcp.Answer{}, errorValue
	}
	chosen, _ := AnswerChosen(taskEvents, hold.Choices)
	return form.AnswerWith(chosen.ChoiceKey)
}
