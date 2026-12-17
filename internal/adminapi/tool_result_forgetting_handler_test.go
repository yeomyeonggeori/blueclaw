package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type recordingToolResultForgetter struct {
	requesterPersonID string
	toolNamePrefix    string
	forgotten         ForgottenToolResults
}

func (forgetter *recordingToolResultForgetter) ForgetToolResults(_ context.Context, requesterPersonID string, toolNamePrefix string) (ForgottenToolResults, error) {
	forgetter.requesterPersonID, forgetter.toolNamePrefix = requesterPersonID, toolNamePrefix
	return forgetter.forgotten, nil
}

func askToForget(handler ToolResultForgettingHandler, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.HandleForget(response, httptest.NewRequest(http.MethodPost, "/admin/api/tool-results/forget", strings.NewReader(body)))
	return response
}

func TestForgettingAToolsResultsAnswersWhatWasForgotten(t *testing.T) {
	forgetter := &recordingToolResultForgetter{forgotten: ForgottenToolResults{TaskRuns: 2, ToolCalls: 3, ModelExchanges: 5}}

	response := askToForget(ToolResultForgettingHandler{Repository: forgetter}, `{"requesterPersonID":" person-1 ","toolNamePrefix":"gmail__"}`)

	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"taskRuns":2,"toolCalls":3,"modelExchanges":5}` {
		t.Fatalf("answered %d %s", response.Code, response.Body.String())
	}
	if forgetter.requesterPersonID != "person-1" || forgetter.toolNamePrefix != "gmail__" {
		t.Fatalf("forgot %q of %q", forgetter.toolNamePrefix, forgetter.requesterPersonID)
	}
}

func TestForgettingNeedsBothAPersonAndAToolNamePrefix(t *testing.T) {
	for _, body := range []string{`{"requesterPersonID":"person-1"}`, `{"toolNamePrefix":"gmail__"}`, `{"requesterPersonID":"person-1","toolNamePrefix":"  "}`, `not json`} {
		forgetter := &recordingToolResultForgetter{}
		if response := askToForget(ToolResultForgettingHandler{Repository: forgetter}, body); response.Code != http.StatusBadRequest || forgetter.toolNamePrefix != "" {
			t.Fatalf("%s answered %d and forgot %q", body, response.Code, forgetter.toolNamePrefix)
		}
	}
}

func TestForgettingIsUnavailableWithoutALedger(t *testing.T) {
	if response := askToForget(ToolResultForgettingHandler{}, `{"requesterPersonID":"person-1","toolNamePrefix":"gmail__"}`); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("answered %d", response.Code)
	}
}
