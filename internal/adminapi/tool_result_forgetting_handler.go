package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type ForgottenToolResults struct {
	TaskRuns       int64 `json:"taskRuns"`
	ToolCalls      int64 `json:"toolCalls"`
	ModelExchanges int64 `json:"modelExchanges"`
}

type ToolResultForgetter interface {
	ForgetToolResults(ctx context.Context, requesterPersonID string, toolNamePrefix string) (ForgottenToolResults, error)
}

type ToolResultForgettingHandler struct {
	Repository ToolResultForgetter
}

type toolResultForgettingRequest struct {
	RequesterPersonID string `json:"requesterPersonID"`
	ToolNamePrefix    string `json:"toolNamePrefix"`
}

func (handler ToolResultForgettingHandler) HandleForget(responseWriter http.ResponseWriter, request *http.Request) {
	if handler.Repository == nil {
		http.Error(responseWriter, "the task ledger is not configured", http.StatusServiceUnavailable)
		return
	}
	var payload toolResultForgettingRequest
	if json.NewDecoder(http.MaxBytesReader(responseWriter, request.Body, 1<<16)).Decode(&payload) != nil {
		http.Error(responseWriter, "invalid request body", http.StatusBadRequest)
		return
	}
	requesterPersonID, toolNamePrefix := strings.TrimSpace(payload.RequesterPersonID), strings.TrimSpace(payload.ToolNamePrefix)
	if requesterPersonID == "" || toolNamePrefix == "" {
		http.Error(responseWriter, "requesterPersonID and toolNamePrefix are required", http.StatusBadRequest)
		return
	}
	forgotten, errorValue := handler.Repository.ForgetToolResults(request.Context(), requesterPersonID, toolNamePrefix)
	if errorValue != nil {
		http.Error(responseWriter, errorValue.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(responseWriter, http.StatusOK, forgotten)
}
