package connectors

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const withheldMessageNoticePhase = "company_rule"

func (connectorRuntime *ConnectorRuntime) UseJudgedRulesProvider(judgedRulesProvider func() []inboundengagement.JudgedRule) {
	connectorRuntime.judgedRulesProvider = judgedRulesProvider
}

func (connectorRuntime *ConnectorRuntime) judgedRules() []inboundengagement.JudgedRule {
	if connectorRuntime.judgedRulesProvider == nil {
		return nil
	}
	return connectorRuntime.judgedRulesProvider()
}

func (connectorRuntime *ConnectorRuntime) UseWithheldMessageStore(withheldMessages WithheldMessageStore) {
	connectorRuntime.withheldMessages = withheldMessages
}

func (connectorRuntime *ConnectorRuntime) logJudgedRuleVerdicts(judgments []inboundengagement.Judgment) {
	for _, judgment := range judgments {
		for _, verdict := range judgment.JudgedRules {
			connectorRuntime.logger.Info("connector.judged_rule.judged",
				slog.String("messageID", judgment.MessageID),
				slog.String("rule", verdict.Rule.Name),
				slog.String("action", string(verdict.Rule.Action)),
				slog.Float64("probability", verdict.Probability),
				slog.Bool("fired", verdict.IsFired),
			)
		}
	}
}

func (connectorRuntime *ConnectorRuntime) withholdsBlockedTurn(ctx context.Context, turn *inboundTurn) (ConnectorRuntimeResult, bool) {
	if turn.isWithheld {
		return withheldTurnResult(turn), true
	}
	if !inboundengagement.HasBlockingRule(connectorRuntime.judgedRules()) || isIgnoredWithoutDeciding(turn.event) {
		return ConnectorRuntimeResult{}, false
	}
	judgment, errorValue := connectorRuntime.judgeTurn(withConnectorEvent(ctx, turn.event), turn)
	if errorValue != nil {
		connectorRuntime.logger.Warn("connector."+turn.platform+".judged_rule.unjudged", slog.String("messageID", turn.event.MessageID), slog.String("error", errorValue.Error()))
		return ConnectorRuntimeResult{}, false
	}
	decision, isWithheld := inboundengagement.WithheldDecision(judgment)
	if !isWithheld {
		return ConnectorRuntimeResult{}, false
	}
	turn.isWithheld = true
	turn.addressingLaunch = decision
	turn.withheldDispatchID = connectorRuntime.withholdMessage(ctx, turn, decision.WithheldBy)
	return withheldTurnResult(turn), true
}

func withheldTurnResult(turn *inboundTurn) ConnectorRuntimeResult {
	return ConnectorRuntimeResult{Handled: true, Platform: turn.platform, Ignored: true, Reason: inboundengagement.BlockedByCompanyRuleReason, ReplyDispatchID: turn.withheldDispatchID}
}

func (connectorRuntime *ConnectorRuntime) withholdMessage(ctx context.Context, turn *inboundTurn, rules []inboundengagement.JudgedRule) string {
	ruleNames := judgedRuleNames(rules)
	connectorRuntime.logger.Info("connector."+turn.platform+".ingress.withheld", slog.String("messageID", turn.event.MessageID), slog.String("reason", inboundengagement.BlockedByCompanyRuleReason), slog.String("rules", strings.Join(ruleNames, ", ")))
	withheldAt := time.Now()
	for _, messageID := range withheldMessageIDsOf(turn.event) {
		withheld := WithheldMessage{Platform: turn.platform, ConversationID: turn.event.ConversationID, MessageID: messageID, RuleNames: ruleNames, WithheldAt: withheldAt}
		if errorValue := connectorRuntime.withheldMessages.RecordWithheldMessage(ctx, withheld); errorValue != nil {
			connectorRuntime.logger.Error("connector."+turn.platform+".withheld_message.unrecorded", slog.String("messageID", messageID), slog.String("error", errorValue.Error()))
		}
	}
	return connectorRuntime.tellOfWithheldMessage(ctx, turn, rules)
}

func withheldMessageIDsOf(event PlatformInboundEvent) []string {
	messageIDs := []string{}
	for _, message := range append(append([]PendingRequestMessage{}, event.PreviousMessages...), pendingMessageFromEvent(event)) {
		if messageID := strings.TrimSpace(message.MessageID); messageID != "" && !slices.Contains(messageIDs, messageID) {
			messageIDs = append(messageIDs, messageID)
		}
	}
	return messageIDs
}

func (connectorRuntime *ConnectorRuntime) tellOfWithheldMessage(ctx context.Context, turn *inboundTurn, rules []inboundengagement.JudgedRule) string {
	notice, generation := (agentcontract.FailureNoticeGenerator{LanguageModel: connectorRuntime.noticeLanguageModel}).Generate(ctx, withheldMessageReport(turn.event, rules))
	reply := OutboundReply{Message: notice.SendableMessage(), ReplyKind: connectorReplyKindUserNotice, FailureNotice: notice}
	dispatchID, errorValue := turn.sendReply(withConnectorEvent(ctx, turn.event), turn.replyTarget, reply)
	if errorValue != nil {
		connectorRuntime.logger.Error("connector."+turn.platform+".withheld_notice.failed", slog.String("messageID", turn.event.MessageID), slog.String("error", errorValue.Error()))
		return ""
	}
	connectorRuntime.logger.Info("connector."+turn.platform+".withheld_notice.sent", slog.String("messageID", turn.event.MessageID), slog.String("source", generation.Source), slog.String("replyDispatchID", dispatchID))
	return dispatchID
}

func withheldMessageReport(event PlatformInboundEvent, rules []inboundengagement.JudgedRule) agentcontract.FailureReport {
	return agentcontract.FailureReport{
		Phase:              withheldMessageNoticePhase,
		StopReason:         inboundengagement.BlockedByCompanyRuleReason,
		FailedOperation:    "handling the person's latest message",
		SafeFailureSummary: "The agent did not handle the person's latest message and kept it away from every model, because the company's rules forbid sending this content to an outside model. The rules it matched: " + describedJudgedRules(rules) + ".",
		RawError:           "message withheld by company rule: " + strings.Join(judgedRuleNames(rules), ", "),
		ResponseLanguage:   firstNonEmptyString(event.ResponseLanguage, event.Context.ResponseLanguage),
		DiagnosticEventID:  strings.TrimSpace(event.MessageID) + ":" + withheldMessageNoticePhase,
	}
}

func judgedRuleNames(rules []inboundengagement.JudgedRule) []string {
	names := make([]string, 0, len(rules))
	for _, rule := range rules {
		names = append(names, rule.Name)
	}
	return names
}

func describedJudgedRules(rules []inboundengagement.JudgedRule) string {
	described := make([]string, 0, len(rules))
	for _, rule := range rules {
		described = append(described, strings.TrimSpace(rule.Name)+" ("+strings.TrimSpace(rule.Description)+")")
	}
	return strings.Join(described, "; ")
}

func (connectorRuntime *ConnectorRuntime) eventKeptFromModels(ctx context.Context, event PlatformInboundEvent) PlatformInboundEvent {
	event.Context = connectorRuntime.visibleContextKeptFromModels(ctx, event.Platform, event.Context)
	return event
}

func (connectorRuntime *ConnectorRuntime) historyFetcherFor(adapter PlatformAdapter) historyFetcher {
	return func(ctx context.Context, historyCursor string, limit int) (VisibleContext, error) {
		visibleContext, errorValue := adapter.FetchHistory(ctx, historyCursor, limit)
		if errorValue != nil {
			return VisibleContext{}, errorValue
		}
		return connectorRuntime.visibleContextKeptFromModels(ctx, adapter.Name(), visibleContext), nil
	}
}

type historyFetcher func(ctx context.Context, historyCursor string, limit int) (VisibleContext, error)

func (connectorRuntime *ConnectorRuntime) visibleContextKeptFromModels(ctx context.Context, platform string, visibleContext VisibleContext) VisibleContext {
	messageIDs := visibleContextMessageIDs(visibleContext)
	if len(messageIDs) == 0 {
		return visibleContext
	}
	withheldMessageIDs, errorValue := connectorRuntime.withheldMessages.WithheldMessageIDs(ctx, platform, messageIDs)
	if errorValue != nil {
		connectorRuntime.logger.Error("connector."+platform+".withheld_message.unreadable", slog.String("error", errorValue.Error()))
		withheldMessageIDs = messageIDs
	}
	return withoutMessages(visibleContext, withheldMessageIDs)
}

func visibleContextMessageIDs(visibleContext VisibleContext) []string {
	messageIDs := []string{}
	for _, message := range visibleContext.Messages {
		if messageID := strings.TrimSpace(message.ID); messageID != "" {
			messageIDs = append(messageIDs, messageID)
		}
	}
	for _, material := range visibleContext.Materials {
		if messageID := strings.TrimSpace(material.MessageID); messageID != "" {
			messageIDs = append(messageIDs, messageID)
		}
	}
	return messageIDs
}

func withoutMessages(visibleContext VisibleContext, messageIDs []string) VisibleContext {
	if len(messageIDs) == 0 {
		return visibleContext
	}
	isWithheld := func(messageID string) bool { return slices.Contains(messageIDs, strings.TrimSpace(messageID)) }
	visibleContext.Messages = slices.DeleteFunc(slices.Clone(visibleContext.Messages), func(message VisibleContextMessage) bool { return isWithheld(message.ID) })
	visibleContext.Materials = slices.DeleteFunc(slices.Clone(visibleContext.Materials), func(material InputAttachment) bool { return isWithheld(material.MessageID) })
	return visibleContext
}
