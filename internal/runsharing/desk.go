package runsharing

import (
	"context"
	"errors"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

var ErrNobodyAsked = errors.New("nobody by that ID asked to read this run")

type Question struct {
	TaskRun        task.TaskRun
	ReaderPersonID string
	PageURL        string
}

type PostedQuestion struct {
	Platform       string `json:"platform"`
	ConversationID string `json:"conversationID"`
	ReplyTargetID  string `json:"replyTargetID"`
	MessageID      string `json:"messageID"`
}

type Messenger interface {
	AskToShare(ctx context.Context, question Question) (PostedQuestion, error)
	CloseQuestion(ctx context.Context, question Question, posted PostedQuestion, state State)
	TellReader(ctx context.Context, question Question, state State)
}

type Runs interface {
	ListTaskEvent(taskRunID string) []agentcontract.TaskEvent
	AppendTaskEventWithError(taskRunID string, name string, body string) (agentcontract.TaskEvent, error)
}

type Desk struct {
	Runs      Runs
	Messenger Messenger
}

func (desk Desk) Ask(ctx context.Context, question Question) error {
	posted, errorValue := desk.Messenger.AskToShare(ctx, question)
	if errorValue != nil {
		return errorValue
	}
	_, errorValue = desk.Runs.AppendTaskEventWithError(question.TaskRun.TaskRunID, task.TaskEventRunContentRequested, marshal(request{ReaderPersonID: question.ReaderPersonID, PageURL: question.PageURL, Question: posted}))
	return errorValue
}

func (desk Desk) Answer(ctx context.Context, taskRun task.TaskRun, readerPersonID string, isShared bool) (State, bool, error) {
	events := desk.Runs.ListTaskEvent(taskRun.TaskRunID)
	reader, isAsking := ReaderOf(events, readerPersonID)
	if !isAsking {
		return "", false, ErrNobodyAsked
	}
	state := stateOf(task.TaskEventRunContentAnswered, isShared)
	if reader.State == state {
		return state, false, nil
	}
	if _, errorValue := desk.Runs.AppendTaskEventWithError(taskRun.TaskRunID, task.TaskEventRunContentAnswered, answerBody(readerPersonID, isShared)); errorValue != nil {
		return "", false, errorValue
	}
	asked := latestRequestOf(events, readerPersonID)
	question := Question{TaskRun: taskRun, ReaderPersonID: readerPersonID, PageURL: asked.PageURL}
	if reader.State == StateRequested {
		desk.Messenger.CloseQuestion(ctx, question, asked.Question, state)
	}
	desk.Messenger.TellReader(ctx, question, state)
	return state, true, nil
}
