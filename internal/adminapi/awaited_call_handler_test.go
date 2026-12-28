package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type awaitedCallInOneThread struct {
	placement agentcontract.MessagePlacement
}

func (awaited awaitedCallInOneThread) CallAwaitingReply(personID string, platform string, placement agentcontract.MessagePlacement) (approvalgate.AwaitedCall, bool) {
	if personID != "person-1" || platform != "buzz" || placement != awaited.placement {
		return approvalgate.AwaitedCall{}, false
	}
	return approvalgate.AwaitedCall{ToolName: "message_delete", SideEffectClass: "destructive"}, true
}

func TestTheCallAwaitingAReplyIsAnsweredOverHTTP(t *testing.T) {
	handler := AwaitedCallHandler{AwaitedCalls: awaitedCallInOneThread{placement: agentcontract.MessagePlacement{ConversationID: "buzz:room", ReplyTargetID: "buzz:room:root", IsThread: true}}}

	for body, expected := range map[string]string{
		`{"requesterPersonID":"person-1","platform":"buzz","conversationID":"buzz:room","replyTargetID":"buzz:room:root","isThread":true}`:  `{"isAwaiting":true,"toolName":"message_delete","sideEffectClass":"destructive"}`,
		`{"requesterPersonID":"person-1","platform":"buzz","conversationID":"buzz:room","replyTargetID":"buzz:room:other","isThread":true}`: `{"isAwaiting":false,"toolName":"","sideEffectClass":""}`,
	} {
		responseRecorder := httptest.NewRecorder()
		handler.HandleFindAwaitedCall(responseRecorder, httptest.NewRequest(http.MethodPost, "/admin/api/held-call/awaiting", strings.NewReader(body)))
		if answered := strings.TrimSpace(responseRecorder.Body.String()); responseRecorder.Code != http.StatusOK || answered != expected {
			t.Fatalf("%s answered %d %s, expected %s", body, responseRecorder.Code, answered, expected)
		}
	}
}
