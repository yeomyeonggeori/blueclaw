package connectors

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type MessagePlacement = agentcontract.MessagePlacement

type PostedQuestion struct {
	ConversationID string
	ReplyTargetID  string
	MessageID      string
}

func placementOf(event PlatformInboundEvent) MessagePlacement {
	return MessagePlacement{
		ConversationID: event.ConversationID,
		ReplyTargetID:  event.ReplyTargetID,
		IsThread:       eventIsThreadReply(event),
	}
}

func (question PostedQuestion) IsAnsweredBy(reply MessagePlacement) bool {
	if question.isInThread() {
		return agentcontract.IsReplyInThread(question.ConversationID, question.ReplyTargetID, reply)
	}
	if !reply.IsThread {
		return reply.ConversationID == question.ConversationID
	}
	return agentcontract.IsReplyInThread(question.ConversationID, question.threadRootedAtQuestion(), reply)
}

func (question PostedQuestion) isInThread() bool {
	replyTargetID := strings.TrimSpace(question.ReplyTargetID)
	return replyTargetID != "" && replyTargetID != question.ConversationID
}

func (question PostedQuestion) threadRootedAtQuestion() string {
	return question.ConversationID + ":" + question.MessageID
}
