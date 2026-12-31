package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func wordsOnlyConfiguration(endpoint string) config.RuntimeConfiguration {
	configuration := config.RuntimeConfiguration{}
	configuration.LanguageModel.WordsOnly = config.ModelEndpointConfiguration{Endpoint: endpoint, Model: "small"}
	return configuration
}

func TestAConfigurationThatNamesNoWordsOnlyModelHasNone(t *testing.T) {
	if provider, errorValue := NewConfiguredWordsOnlyModel(config.RuntimeConfiguration{}); provider != nil || errorValue != nil {
		t.Fatalf("got %v, %v", provider, errorValue)
	}
}

func TestAWordsOnlyModelThatCallsNoToolsIsAskedByResponseFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		asked := map[string]any{}
		json.NewDecoder(request.Body).Decode(&asked)
		if asked["tools"] != nil {
			http.Error(response, "this model calls no tools", http.StatusBadRequest)
			return
		}
		if asked["response_format"] == nil {
			t.Error("the schema was not sent")
		}
		response.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"where\":\"reply\"}"}}]}`))
	}))
	defer server.Close()
	provider, errorValue := NewConfiguredWordsOnlyModel(wordsOnlyConfiguration(server.URL))
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	response, errorValue := provider.GenerateStructuredResponse(context.Background(), model.StructuredResponseRequest{
		Messages:               []model.Message{{Role: "user", Content: "안녕"}},
		StructuredOutputSchema: model.StructuredOutputSchema{Name: "sorting", Document: `{"type":"object"}`},
	})

	if errorValue != nil || response.Content != `{"where":"reply"}` {
		t.Fatalf("got %+v, %v", response, errorValue)
	}
}

func TestAWordsOnlyModelThatIsNotReadyIsNotWaitedFor(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		requests++
		http.Error(response, "the model is being downloaded", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	provider, _ := NewConfiguredWordsOnlyModel(wordsOnlyConfiguration(server.URL))

	if _, errorValue := provider.GenerateChatCompletion(context.Background(), model.ChatCompletionRequest{}); errorValue == nil || requests != 1 {
		t.Fatalf("asked %d times: %v", requests, errorValue)
	}
}
