package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
)

var (
	ErrLeftUnanswered = errors.New("the work ended and nothing was said to the person who asked")
	errReplyIsEmpty   = errors.New("the reply has neither words nor a file")
)

var eventsOfReadingAMessage = []string{
	agentcontract.TaskEventTaskSteerApplied,
	agentcontract.TaskEventConfirmationReplyClassified,
	task.TaskEventSteerPrompted,
}

func (connectorRuntime *ConnectorRuntime) answeringThrough(turn *inboundTurn, deliver ReplySender) ReplySender {
	return func(ctx context.Context, replyTarget ReplyTarget, reply OutboundReply) (string, error) {
		if strings.TrimSpace(reply.Message) == "" && len(reply.Attachments) == 0 {
			return "", errReplyIsEmpty
		}
		reply.AnsweredMessageIDs = connectorRuntime.messagesAnsweredBy(reply.TaskRunID, turn.event.MessageID)
		dispatchID, errorValue := deliver(ctx, replyTarget, reply)
		turn.hasSpoken = turn.hasSpoken || errorValue == nil
		turn.sendingFailure = errorValue
		return dispatchID, errorValue
	}
}

func (connectorRuntime *ConnectorRuntime) messagesAnsweredBy(taskRunID string, openingMessageID string) []string {
	answered := []string{}
	if trimmed := strings.TrimSpace(openingMessageID); trimmed != "" {
		answered = append(answered, trimmed)
	}
	if strings.TrimSpace(taskRunID) == "" {
		return answered
	}
	for _, messageID := range messagesReadIn(connectorRuntime.taskRunService.ListTaskEvent(taskRunID)) {
		if !slices.Contains(answered, messageID) {
			answered = append(answered, messageID)
		}
	}
	return answered
}

func messagesReadIn(taskEvents []task.TaskEvent) []string {
	read, written := []string{}, []string{}
	for _, taskEvent := range taskEvents {
		switch messageID := messageNamedBy(taskEvent); {
		case isStopInItsThread(taskEvent):
			read = append(read, written...)
		case messageID == "":
		case taskEvent.Name == agentcontract.TaskEventTaskSteerRequested:
			written = append(written, messageID)
		case slices.Contains(eventsOfReadingAMessage, taskEvent.Name):
			read = append(read, messageID)
		}
	}
	return read
}

func messageNamedBy(taskEvent task.TaskEvent) string {
	var body struct {
		MessageID string `json:"messageID"`
	}
	if json.Unmarshal([]byte(taskEvent.Body), &body) != nil {
		return ""
	}
	return strings.TrimSpace(body.MessageID)
}

func FindTaskRunOfMessage(taskRunStore taskstate.TaskRunStore, personID string, sourceReference string, messageID string) (task.TaskRun, bool) {
	if launched, isLaunched := FindTaskRunBySourceReference(taskRunStore, personID, sourceReference); isLaunched {
		return launched, true
	}
	for _, taskRun := range taskRunStore.ListTaskRunByPersonID(personID) {
		if slices.Contains(messagesReadIn(taskRunStore.ListTaskEvent(taskRun.TaskRunID)), strings.TrimSpace(messageID)) {
			return taskRun, true
		}
	}
	return task.TaskRun{}, false
}

func (turn *inboundTurn) unansweredAfter(result ConnectorRuntimeResult) error {
	if turn.hasSpoken || result.isAnsweredElsewhere || isMultiPersonConversation(turn.event) {
		return nil
	}
	return errors.Join(ErrLeftUnanswered, turn.sendingFailure)
}

func (sessionTurn *SessionTurn) DeliverReplyOfSettledRun(ctx context.Context, taskRun task.TaskRun) error {
	if isMultiPersonConversation(sessionTurn.turn.event) || isReplyInOtherHands(sessionTurn.connectorRuntime.taskRunService.ListTaskEvent(taskRun.TaskRunID)) {
		return nil
	}
	return sessionTurn.DeliverReply(ctx, agentcontract.AgentTurnResult{TaskRun: taskRun, FinishMessage: taskRun.Result})
}

func isReplyInOtherHands(taskEvents []task.TaskEvent) bool {
	return hasRepliedSinceItLastRan(taskEvents) || slices.ContainsFunc(taskEvents, func(taskEvent task.TaskEvent) bool {
		return taskEvent.Name == agentcontract.TaskEventTaskAutoResumeAttempted
	})
}

func hasRepliedSinceItLastRan(taskEvents []task.TaskEvent) bool {
	for _, taskEvent := range slices.Backward(taskEvents) {
		switch taskEvent.Name {
		case agentcontract.TaskEventConnectorReplySent:
			return true
		case agentcontract.TaskEventTaskRunning:
			return false
		}
	}
	return false
}
