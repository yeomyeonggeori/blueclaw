package connectors

import (
	"context"
	"log/slog"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type ReplySender func(context.Context, ReplyTarget, OutboundReply) (string, error)

type SessionTurn struct {
	connectorRuntime *ConnectorRuntime
	turn             *inboundTurn
}

func (connectorRuntime *ConnectorRuntime) OpenSessionTurn(ctx context.Context, event PlatformInboundEvent, personID string, sendReply ReplySender) *SessionTurn {
	event = withGatewayDecision(event)
	adapter, errorValue := connectorRuntime.findAdapter(event.Platform)
	if errorValue != nil {
		connectorRuntime.logger.Warn("connector.session.adapter_missing", slog.String("platform", event.Platform), slog.String("messageID", event.MessageID), slog.String("error", errorValue.Error()))
	}
	replyTarget := replyTargetOf(event)
	return &SessionTurn{connectorRuntime: connectorRuntime, turn: &inboundTurn{
		adapter:        adapter,
		platform:       event.Platform,
		event:          connectorRuntime.eventKeptFromModels(ctx, event),
		replyTarget:    replyTarget,
		sendReply:      connectorRuntime.recordingDelivery(sendReply),
		personID:       personID,
		personAccess:   connectorRuntime.identityService.ResolvePersonAccess(personID),
		requesterEmail: connectorRuntime.requesterEmailForEvent(personID, event),
	}}
}

func (sessionTurn *SessionTurn) AnswerParkedQuestion(ctx context.Context) ParkedAnswer {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	ctx = connectorRuntime.withInboundRequester(ctx, turn)
	if _, isWithheld := connectorRuntime.withholdsBlockedTurn(ctx, turn); isWithheld {
		return ParkedAnswer{}
	}
	return connectorRuntime.answerParkedQuestion(withConnectorEvent(ctx, turn.event), turn)
}

func (sessionTurn *SessionTurn) ResolveEngagement(ctx context.Context) inboundengagement.Decision {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	ctx = connectorRuntime.withInboundRequester(ctx, turn)
	if _, isWithheld := connectorRuntime.withholdsBlockedTurn(ctx, turn); isWithheld {
		return turn.addressingLaunch
	}
	if _, hasAsk := connectorRuntime.findPendingAskInteraction(turn.personID, turn.event); hasAsk || turn.movedOnRun != nil {
		turn.addressingLaunch = inboundengagement.Decision{ShouldLaunch: true}
		return turn.addressingLaunch
	}
	turn.addressingLaunch = connectorRuntime.resolveEngagement(ctx, turn.platform, turn.event, func(ctx context.Context) (inboundengagement.Judgment, error) {
		return connectorRuntime.judgeTurn(withConnectorEvent(ctx, turn.event), turn)
	})
	if turn.addressingLaunch.ReactionEmoji != "" {
		connectorRuntime.addAddressingReaction(ctx, turn.platform, turn.adapter, turn.event, turn.addressingLaunch.ReactionEmoji)
	}
	connectorRuntime.rememberHeard(ctx, turn)
	return turn.addressingLaunch
}

func (sessionTurn *SessionTurn) ApplyTaskControl(ctx context.Context) bool {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	if turn.adapter == nil {
		return false
	}
	ctx = withConnectorEvent(connectorRuntime.withInboundRequester(ctx, turn), turn.event)
	_, isHandled := connectorRuntime.handleTaskControlIfRequested(ctx, turn.platform, turn.adapter, turn.event, turn.replyTarget, turn.personID, turn.sendReply)
	return isHandled
}

func (sessionTurn *SessionTurn) SettleBesideTheTurnInFlight(ctx context.Context) (bool, error) {
	if sessionTurn.ApplyTaskControl(ctx) {
		return true, nil
	}
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	if turn.adapter == nil {
		return false, nil
	}
	ctx = withConnectorEvent(connectorRuntime.withInboundRequester(ctx, turn), turn.event)
	if !connectorRuntime.isAboutTheOpenTask(ctx, turn) {
		return false, nil
	}
	_, isSettled, errorValue := connectorRuntime.resolveOpenInteractions(ctx, turn)
	return isSettled, errorValue
}

func (sessionTurn *SessionTurn) PrepareLaunch(ctx context.Context, launchRequest agentruntime.TaskLaunchRequest) (agentruntime.TaskLaunchRequest, bool, error) {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	ctx = connectorRuntime.withInboundRequester(ctx, turn)
	if turn.adapter == nil {
		return withTurnMessage(launchRequest, turn.event, nil), false, nil
	}
	ctx = withConnectorEvent(ctx, turn.event)
	if _, isAnswered, errorValue := connectorRuntime.resolveOpenInteractions(ctx, turn); isAnswered {
		return launchRequest, true, errorValue
	}
	connectorRuntime.resolveTurnActiveGoal(ctx, turn)
	connectorRuntime.prepareTurnForLaunch(ctx, turn)
	if errorValue := ctx.Err(); errorValue != nil {
		return launchRequest, false, errorValue
	}
	resolver := connectorRuntime.attachmentMaterialResolverFor(turn.adapter, turn.personID, turn.event)
	return withTurnContinuation(withTurnMessage(launchRequest, turn.event, resolver), connectorRuntime.conversationTurnFor(turn)), false, nil
}

func (sessionTurn *SessionTurn) DeliverReply(ctx context.Context, turnResult agentcontract.AgentTurnResult) error {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	ctx = connectorRuntime.withInboundRequester(ctx, turn)
	notDelivered := []*FilesNotDelivered{}
	sendNoting := func(ctx context.Context, replyTarget ReplyTarget, reply OutboundReply) (string, error) {
		dispatchID, errorValue := turn.sendReply(ctx, replyTarget, reply)
		if undelivered, isUndelivered := filesNotDeliveredIn(errorValue); isUndelivered {
			notDelivered = append(notDelivered, undelivered)
		}
		return dispatchID, errorValue
	}
	connectorRuntime.closeMovedOnRunLeftBehind(turn, turnResult.TaskRun.TaskRunID)
	_, errorValue := connectorRuntime.dispatchTaskReply(withConnectorEvent(ctx, turn.event), turn.platform, turn.adapter, turn.event, turn.replyTarget, turnResult, turn.engagedAckEmojiName, sendNoting)
	for _, undelivered := range notDelivered {
		connectorRuntime.tellOfFilesNotDelivered(ctx, turn, turnResult.TaskRun.TaskRunID, undelivered)
	}
	return errorValue
}

func (sessionTurn *SessionTurn) PostParkedQuestion(ctx context.Context, taskRunID string, holdID string) error {
	connectorRuntime, turn := sessionTurn.connectorRuntime, sessionTurn.turn
	return connectorRuntime.postParkedQuestion(withConnectorEvent(connectorRuntime.withInboundRequester(ctx, turn), turn.event), turn, taskRunID, holdID)
}

func (connectorRuntime *ConnectorRuntime) deliverApprovalQuestion(ctx context.Context, turn *inboundTurn, taskRunID string, question string, interaction *AskInteraction) (string, error) {
	reply := OutboundReply{Message: question, TaskRunID: taskRunID, ReplyKind: connectorReplyKindApprovalQuestion, Interaction: interaction}
	dispatchID, errorValue := turn.sendReply(withConnectorEvent(ctx, turn.event), turn.replyTarget, reply)
	if errorValue != nil {
		connectorRuntime.appendConnectorReplyEvent(taskRunID, agentcontract.TaskEventConnectorReplyFailed, connectorReplyEventBody(turn.event, reply, "", "", errorValue.Error()))
		connectorRuntime.logger.Error("connector."+turn.platform+".outbound.failed", slog.String("taskRunID", taskRunID), slog.String("replyKind", reply.ReplyKind), slog.String("error", errorValue.Error()))
		return "", errorValue
	}
	connectorRuntime.logger.Info("connector."+turn.platform+".outbound.sent", slog.String("taskRunID", taskRunID), slog.String("replyKind", reply.ReplyKind), slog.String("replyDispatchID", dispatchID))
	return dispatchID, nil
}

func (sessionTurn *SessionTurn) ShowProgressBeforeAddressing(ctx context.Context) {
	if sessionTurn.turn.adapter == nil || !shouldStartProgressBeforeAddressing(sessionTurn.turn.event) {
		return
	}
	sessionTurn.connectorRuntime.showTurnProgress(ctx, sessionTurn.turn)
}

func (sessionTurn *SessionTurn) EndProgress() {
	sessionTurn.turn.endProgress()
}
