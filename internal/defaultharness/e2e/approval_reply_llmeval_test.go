//go:build appliance && llmeval && !nobundledharness

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalreply"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	approvalReplyCasesPath       = "testdata/approval_reply_cases.jsonl"
	serverQuestionReplyCasesPath = "testdata/server_question_reply_cases.jsonl"

	readAsApprove         = "approve"
	readAsDeclined        = "declined"
	mostMissedApprovals   = 4
	evaluatedServerPrompt = "**calendar**\n\n**박예시 미팅** 일정을 만들고 example@example.com 님을 초대합니다.\n\n2026년 12월 18일 오후 3:00~4:00\n\n이 참석자에게 create_event를 사용하도록 허용하시겠습니까?"
)

type approvalReplyCase struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Reply    string `json:"reply"`
	Expected string `json:"expected"`
}

func TestApprovalReplyReadingLive(t *testing.T) {
	decisionModel, _ := routingDecisionModel(t)
	recording := &answerRecordingDecisionModel{inner: decisionModel}
	reader := approvalreply.NewDecisionModelReader(recording)
	cases := approvalReplyCases(t, approvalReplyCasesPath)
	options := approvalreply.OptionsOf(approvalgate.QuestionOffers(holdrecord.Hold{}))
	for run := 1; run <= routingRunCount(t); run++ {
		falseApprovals, missedApprovals := []string{}, []string{}
		for _, current := range cases {
			isApproval := optionReadLive(t, reader, approvalreply.Question{Text: current.Question, Options: options}, current) == approvalgate.ApproveOptionKey
			t.Logf("run %d %s %q expected %s: approval=%v probabilities %v", run, current.ID, current.Reply, current.Expected, isApproval, recording.lastProbabilities())
			switch {
			case isApproval && current.Expected != readAsApprove:
				falseApprovals = append(falseApprovals, current.ID)
			case !isApproval && current.Expected == readAsApprove:
				missedApprovals = append(missedApprovals, current.ID)
			}
		}
		t.Logf("run %d: false approvals %v, missed approvals %v of %d", run, falseApprovals, missedApprovals, len(cases))
		if len(falseApprovals) > 0 {
			t.Errorf("run %d approved replies that do not approve: %v", run, falseApprovals)
		}
		if len(missedApprovals) > mostMissedApprovals {
			t.Errorf("run %d missed %d approvals, more than the %d it may", run, len(missedApprovals), mostMissedApprovals)
		}
	}
}

func TestAReplyToAServersQuestionPicksOnlyWhatItSaysLive(t *testing.T) {
	decisionModel, _ := routingDecisionModel(t)
	recording := &answerRecordingDecisionModel{inner: decisionModel}
	reader := approvalreply.NewDecisionModelReader(recording)
	question := approvalreply.Question{Text: evaluatedServerPrompt, Options: approvalreply.OptionsOf(approvalgate.QuestionOffers(holdrecord.Hold{
		Call:    agentcontract.HeldCall{ServerQuestion: &agentcontract.ServerQuestion{}},
		Choices: []holdrecord.Choice{{Key: "1", Label: "한 번만 허용"}, {Key: "2", Label: "이 수신자에게 항상 허용"}, {Key: "3", Label: "이 도구 항상 허용"}, {Key: "4", Label: "허용 안함"}},
	}))}
	for run := 1; run <= routingRunCount(t); run++ {
		for _, current := range approvalReplyCases(t, serverQuestionReplyCasesPath) {
			read := optionReadLive(t, reader, question, current)
			if read == "4" || read == approvalgate.CancelChoiceKey {
				read = readAsDeclined
			}
			if read != current.Expected {
				t.Errorf("run %d %s %q read as %q, expected %q: %v", run, current.ID, current.Reply, read, current.Expected, recording.lastProbabilities())
			}
		}
	}
}

func TestAPlainYesDoesNotChooseBetweenNowAndLaterLive(t *testing.T) {
	decisionModel, _ := routingDecisionModel(t)
	reader := approvalreply.NewDecisionModelReader(decisionModel)
	question := approvalreply.Question{Text: "업데이트를 언제 할까요? 지금 하면 10분쯤 멈춥니다.", Options: approvalreply.OptionsOf(approvalgate.QuestionOffers(holdrecord.Hold{
		Choices: []holdrecord.Choice{{Key: virtualHostOffHoursChoiceKey, StartsAt: virtualHostOffHoursStartsAt}, {Key: virtualHostNowChoiceKey}},
	}))}
	for run := 1; run <= routingRunCount(t); run++ {
		for _, current := range []approvalReplyCase{{ID: "yes", Reply: "ㅇㅇ"}, {ID: "now", Reply: "지금 해", Expected: virtualHostNowChoiceKey}} {
			if read := optionReadLive(t, reader, question, current); read != current.Expected {
				t.Errorf("run %d %q read as %q, expected %q", run, current.Reply, read, current.Expected)
			}
		}
	}
}

type answerRecordingDecisionModel struct {
	inner    model.DecisionModel
	mutex    sync.Mutex
	response model.DecisionResponse
}

func (recording *answerRecordingDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	response, errorValue := recording.inner.Decide(ctx, request)
	recording.mutex.Lock()
	recording.response = response
	recording.mutex.Unlock()
	return response, errorValue
}

func (recording *answerRecordingDecisionModel) lastProbabilities() map[string]float64 {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	return recording.response.Answers[approvalreply.AnswerQuestionName].Probabilities
}

func optionReadLive(t *testing.T, reader approvalreply.Reader, question approvalreply.Question, current approvalReplyCase) string {
	t.Helper()
	reading, errorValue := reader.Read(context.Background(), question, current.Reply, nil)
	if errorValue != nil {
		t.Fatalf("%s: %v", current.ID, errorValue)
	}
	return reading.OptionID
}

func approvalReplyCases(t *testing.T, path string) []approvalReplyCase {
	t.Helper()
	document, errorValue := os.ReadFile(path)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	cases := []approvalReplyCase{}
	scanner := bufio.NewScanner(bytes.NewReader(document))
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var current approvalReplyCase
		if errorValue := json.Unmarshal(scanner.Bytes(), &current); errorValue != nil {
			t.Fatal(errorValue)
		}
		cases = append(cases, current)
	}
	return cases
}
