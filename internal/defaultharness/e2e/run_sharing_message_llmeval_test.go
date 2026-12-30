//go:build appliance && llmeval && !nobundledharness

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
)

func TestRunSharingMessagesLive(t *testing.T) {
	model := liveMemoryModel(t, os.Getenv("BLUECLAW_E2E_LLM_ENDPOINT"), os.Getenv("BLUECLAW_E2E_LLM_UNIX_SOCKET"))
	const request = "지난달 거래처별 미수금 표로 만들어서 PDF로 보내줘"
	for _, language := range []string{"ko", "en"} {
		for _, situation := range []runsharing.State{runsharing.StateRequested, runsharing.StateShared, runsharing.StateDeclined} {
			facts := runsharing.MessageFacts{Situation: situation, Administrator: "샘플 이", Requester: "예시 박", ResponseLanguage: language}
			if situation == runsharing.StateRequested {
				facts.Request = request
			}
			message, errorValue := runsharing.WordMessage(context.Background(), model, facts)
			if errorValue != nil {
				t.Fatal(errorValue)
			}
			t.Logf("%s %s: %s", language, situation, message)
			named := "이샘플"
			if situation != runsharing.StateRequested {
				named = "박예시"
			}
			if language == "ko" && !strings.Contains(message, named) {
				t.Errorf("%s does not name %s as a Korean reader does: %s", situation, named, message)
			}
		}
	}
}
