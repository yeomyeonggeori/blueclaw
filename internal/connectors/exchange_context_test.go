package connectors

import (
	"encoding/json"
	"testing"
)

func TestTheExchangeAndTheAgentsOwnMessagesReachTheAgentAsTheMessengerSaidThem(t *testing.T) {
	var visibleContext VisibleContext
	document := `{"messages":[{"speaker":"이샘플","text":"hello"},{"speaker":"김인턴","text":"안녕하십니까.","isFromTheAgent":true}],"hasMoreBefore":false,"historyCursor":"","messagesContinueThisExchange":true}`
	if errorValue := json.Unmarshal([]byte(document), &visibleContext); errorValue != nil {
		t.Fatal(errorValue)
	}

	agentContext := visibleContext.ToAgentVisibleContext()

	if !agentContext.MessagesContinueThisExchange {
		t.Fatal("the agent cannot carry the thread as its conversation unless it is told the history is that thread")
	}
	if agentContext.Messages[0].IsFromTheAgent || !agentContext.Messages[1].IsFromTheAgent {
		t.Fatalf("the agent has to know which earlier replies are its own, got %+v", agentContext.Messages)
	}
}
