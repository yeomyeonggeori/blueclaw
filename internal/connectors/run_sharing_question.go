package connectors

import (
	"context"
	"log/slog"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
)

const runSharingInteraction = "run_sharing"

func (connectorRuntime *ConnectorRuntime) RunSharingDesk() runsharing.Desk {
	return runsharing.Desk{Runs: connectorRuntime.taskRunService, Messenger: connectorRuntime}
}

func (connectorRuntime *ConnectorRuntime) AskToShare(ctx context.Context, question runsharing.Question) (runsharing.PostedQuestion, error) {
	requesterPersonID := question.TaskRun.RequesterPersonID
	turn, isReady := connectorRuntime.requesterDirectMessageTurn(ctx, requesterPersonID)
	if !isReady {
		return runsharing.PostedQuestion{}, errRequesterCannotBeReached
	}
	message, errorValue := connectorRuntime.runSharingMessage(ctx, question, runsharing.StateRequested)
	if errorValue != nil {
		return runsharing.PostedQuestion{}, errorValue
	}
	interaction := connectorRuntime.addressedInteraction(runSharingInteractionOf(question.TaskRun.TaskRunID, question.ReaderPersonID), question.TaskRun.TaskRunID, requesterPersonID, turn)
	messageID, errorValue := turn.sendReply(withConnectorEvent(ctx, turn.event), turn.replyTarget, OutboundReply{Message: message, ReplyKind: connectorReplyKindApprovalQuestion, Interaction: interaction})
	if errorValue != nil {
		return runsharing.PostedQuestion{}, errorValue
	}
	return runsharing.PostedQuestion{Platform: turn.platform, ConversationID: turn.replyTarget.ConversationID, ReplyTargetID: turn.replyTarget.ReplyTargetID, MessageID: messageID}, nil
}

func (connectorRuntime *ConnectorRuntime) CloseQuestion(ctx context.Context, question runsharing.Question, posted runsharing.PostedQuestion, state runsharing.State) {
	optionKey := approvalgate.RejectOptionKey
	if state == runsharing.StateShared {
		optionKey = approvalgate.ApproveOptionKey
	}
	connectorRuntime.publishInteractionResolution(ctx, runSharingInteractionOf(question.TaskRun.TaskRunID, question.ReaderPersonID), postedQuestionRecord{Platform: posted.Platform, ConversationID: posted.ConversationID, ReplyTargetID: posted.ReplyTargetID, MessageID: posted.MessageID}, optionKey)
}

func (connectorRuntime *ConnectorRuntime) TellReader(ctx context.Context, question runsharing.Question, state runsharing.State) {
	if errorValue := connectorRuntime.sendRunSharingAnswer(context.WithoutCancel(ctx), question, state); errorValue != nil {
		connectorRuntime.logger.Warn("connector.run_sharing.reader_not_told", slog.String("taskRunID", question.TaskRun.TaskRunID), slog.String("readerPersonID", question.ReaderPersonID), slog.String("error", errorValue.Error()))
	}
}

func (connectorRuntime *ConnectorRuntime) sendRunSharingAnswer(ctx context.Context, question runsharing.Question, state runsharing.State) error {
	turn, isReady := connectorRuntime.requesterDirectMessageTurn(ctx, question.ReaderPersonID)
	if !isReady {
		return errRequesterCannotBeReached
	}
	message, errorValue := connectorRuntime.runSharingMessage(ctx, question, state)
	if errorValue != nil {
		return errorValue
	}
	_, errorValue = turn.sendReply(withConnectorEvent(ctx, turn.event), turn.replyTarget, OutboundReply{Message: message, ReplyKind: connectorReplyKindUserNotice})
	return errorValue
}

func (connectorRuntime *ConnectorRuntime) runSharingMessage(ctx context.Context, question runsharing.Question, state runsharing.State) (string, error) {
	facts := runsharing.MessageFacts{
		Situation:        state,
		Administrator:    connectorRuntime.identityService.ResolvePersonDisplayName(question.ReaderPersonID),
		Requester:        connectorRuntime.identityService.ResolvePersonDisplayName(question.TaskRun.RequesterPersonID),
		ResponseLanguage: connectorRuntime.companyLocale(),
	}
	if state == runsharing.StateRequested {
		facts.Request = question.TaskRun.Prompt
	}
	message, errorValue := runsharing.WordMessage(ctx, connectorRuntime.noticeLanguageModel, facts)
	if errorValue != nil || question.PageURL == "" {
		return message, errorValue
	}
	return message + "\n\n" + question.PageURL, nil
}

func (connectorRuntime *ConnectorRuntime) answersRunSharing(ctx context.Context, turn *inboundTurn) bool {
	taskRunID, readerPersonID, isRunSharing := runSharingNamedBy(turn.event.AnsweredChoice)
	if !isRunSharing {
		return false
	}
	taskRun, isFound := connectorRuntime.taskRunService.FindTaskRun(taskRunID)
	optionKey, isOffered := pressedOptionKey(turn.event.AnsweredChoice, runSharingInteractionOf(taskRunID, readerPersonID))
	if !isFound || !isOffered || taskRun.RequesterPersonID != turn.personID {
		connectorRuntime.logger.Warn("connector.run_sharing.answer_refused", slog.String("taskRunID", taskRunID), slog.String("personID", turn.personID))
		return true
	}
	if _, _, errorValue := connectorRuntime.RunSharingDesk().Answer(ctx, taskRun, readerPersonID, optionKey == approvalgate.ApproveOptionKey); errorValue != nil {
		connectorRuntime.logger.Error("connector.run_sharing.answer_not_recorded", slog.String("taskRunID", taskRunID), slog.String("error", errorValue.Error()))
	}
	return true
}

func runSharingInteractionOf(taskRunID string, readerPersonID string) *AskInteraction {
	return &AskInteraction{
		InteractionID: strings.Join([]string{runSharingInteraction, taskRunID, readerPersonID}, ":"),
		Kind:          approvalInteractionKind,
		Options:       []AskChoiceOption{{Key: approvalgate.ApproveOptionKey}, {Key: approvalgate.RejectOptionKey}},
	}
}

func runSharingNamedBy(answered *AnsweredChoice) (string, string, bool) {
	if answered == nil {
		return "", "", false
	}
	named, isRunSharing := strings.CutPrefix(strings.TrimSpace(answered.InteractionID), runSharingInteraction+":")
	taskRunID, readerPersonID, isWhole := strings.Cut(named, ":")
	return taskRunID, readerPersonID, isRunSharing && isWhole
}
