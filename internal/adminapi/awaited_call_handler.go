package adminapi

import (
	"encoding/json"
	"net/http"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type AwaitedCalls interface {
	CallAwaitingReply(personID string, platform string, placement agentcontract.MessagePlacement) (approvalgate.AwaitedCall, bool)
}

type AwaitedCallHandler struct {
	AwaitedCalls AwaitedCalls
}

type awaitedCallRequest struct {
	RequesterPersonID string `json:"requesterPersonID"`
	Platform          string `json:"platform"`
	ConversationID    string `json:"conversationID"`
	ReplyTargetID     string `json:"replyTargetID"`
	IsThread          bool   `json:"isThread"`
}

type awaitedCallResponse struct {
	IsAwaiting bool `json:"isAwaiting"`
	approvalgate.AwaitedCall
}

func (handler AwaitedCallHandler) HandleFindAwaitedCall(responseWriter http.ResponseWriter, request *http.Request) {
	if handler.AwaitedCalls == nil {
		writeApprovalError(responseWriter, http.StatusServiceUnavailable, "the parked questions are not configured")
		return
	}
	var asked awaitedCallRequest
	if json.NewDecoder(http.MaxBytesReader(responseWriter, request.Body, 1<<20)).Decode(&asked) != nil {
		writeApprovalError(responseWriter, http.StatusBadRequest, "invalid awaited call request")
		return
	}
	awaitedCall, isAwaiting := handler.AwaitedCalls.CallAwaitingReply(asked.RequesterPersonID, asked.Platform, agentcontract.MessagePlacement{
		ConversationID: asked.ConversationID,
		ReplyTargetID:  asked.ReplyTargetID,
		IsThread:       asked.IsThread,
	})
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(awaitedCallResponse{IsAwaiting: isAwaiting, AwaitedCall: awaitedCall})
}
