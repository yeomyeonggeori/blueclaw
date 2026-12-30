package turnbriefing

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func briefedRequest() agentcontract.AgentTurnRequest {
	return agentcontract.AgentTurnRequest{
		AgentIdentity: agentcontract.AgentIdentity{Name: "인턴킴", Handle: "@internkim"},
		Company:       agentcontract.CompanyContext{Name: "여명거리"},
		RequesterIdentity: agentcontract.RequesterIdentity{
			RequesterName: "Ada",
		},
		ResponseLanguage: "ko",
		MemoryFacts:      []agentcontract.MemoryFact{{Content: "Ada는 금요일 오후에 회의를 잡지 않는다"}},
	}
}

func TestAnAgentIsToldWhoItIsAndWhoIsAsking(t *testing.T) {
	preamble := Preamble(briefedRequest(), "Answer from evidence you have gathered.")

	for _, expectedFragment := range []string{
		"Answer from evidence you have gathered.",
		"인턴킴",
		"@internkim",
		"여명거리",
		"Ada",
		"Write every reply and question to them in Korean.",
		"Ada는 금요일 오후에 회의를 잡지 않는다",
	} {
		if !strings.Contains(preamble, expectedFragment) {
			t.Fatalf("an agent that is told none of this answers as nobody, expected %q in:\n%s", expectedFragment, preamble)
		}
	}
}

func TestAnAgentIsToldWhichCallTheHostAlreadyCarriedOut(t *testing.T) {
	request := briefedRequest()
	request.CarriedOutCalls = []agentcontract.CarriedOutCall{{
		ToolName: "event_delete",
		Result:   toolcontract.ToolResult{Output: toolcontract.ToolOutput{Content: "내일 10시 회의를 삭제했습니다"}},
	}}

	preamble := Preamble(request, "")

	for _, expectedFragment := range []string{"event_delete", "내일 10시 회의를 삭제했습니다", "Do not issue these calls again"} {
		if !strings.Contains(preamble, expectedFragment) {
			t.Fatalf("an agent that is not told this issues the approved call a second time, expected %q in:\n%s", expectedFragment, preamble)
		}
	}
}

func TestACarriedOutCallThatFailedIsReportedAsFailed(t *testing.T) {
	request := briefedRequest()
	request.CarriedOutCalls = []agentcontract.CarriedOutCall{{
		ToolName: "message_send",
		Result:   toolcontract.ToolFailureResult(toolcontract.FailureExternalService, "operation_failed", "connector", "메신저가 응답하지 않았습니다"),
	}}

	preamble := Preamble(request, "")

	if !strings.Contains(preamble, "failed") || !strings.Contains(preamble, "메신저가 응답하지 않았습니다") {
		t.Fatalf("expected the agent to learn the approved call did not go through, got:\n%s", preamble)
	}
}

func TestATurnWithNothingToSayCarriesNoPreamble(t *testing.T) {
	if preamble := Preamble(agentcontract.AgentTurnRequest{}, ""); preamble != "" {
		t.Fatalf("expected no preamble when there is nothing to brief, got %q", preamble)
	}
}

func TestAnAgentIsToldWhatDayItIs(t *testing.T) {
	request := briefedRequest()
	request.EnvironmentNow = time.Date(2026, time.September, 1, 12, 31, 0, 0, time.UTC)

	preamble := Preamble(request, "")

	for _, expectedFragment := range []string{"Now:", "2026-09-01", "This week:"} {
		if !strings.Contains(preamble, expectedFragment) {
			t.Fatalf("an agent that is not told the date reads the newest message in the conversation as today, expected %q in:\n%s", expectedFragment, preamble)
		}
	}
}

func TestARequesterAbroadIsBriefedOnTheirOwnClock(t *testing.T) {
	var event connectors.PlatformInboundEvent
	if errorValue := json.Unmarshal([]byte(`{"context":{"messages":null,"hasMoreBefore":false,"historyCursor":"","requesterTimeZone":"America/Los_Angeles"}}`), &event); errorValue != nil {
		t.Fatal(errorValue)
	}
	request := briefedRequest()
	request.Company.TimeZone = "Asia/Seoul"
	request.EnvironmentNow = time.Date(2026, time.October, 30, 1, 0, 0, 0, time.UTC)
	request.VisibleContext = event.Context.ToAgentVisibleContext()

	preamble := Preamble(request, "")

	if !strings.Contains(preamble, "writing from America/Los_Angeles, where it is 2026-10-29 (Thu) 18:00 -07:00") {
		t.Fatalf("the zone chatd read off the request reaches the clock the agent is briefed on:\n%s", preamble)
	}
}

func TestAnAgentIsToldWhichWordsWereTranscribed(t *testing.T) {
	var event connectors.PlatformInboundEvent
	if errorValue := json.Unmarshal([]byte(`{"context":{"messages":[{"speaker":"이샘플","text":"박예신님께 메일 보내줘","isTranscribed":true}],"hasMoreBefore":false,"historyCursor":"","isRequestTranscribed":true}}`), &event); errorValue != nil {
		t.Fatal(errorValue)
	}
	request := briefedRequest()
	request.VisibleContext = event.Context.ToAgentVisibleContext()

	prompt := Prompt(request, Briefing{})

	for _, fact := range []string{"이샘플 (transcribed speech): 박예신님께 메일 보내줘", agentcontract.TranscribedRequestGuidance} {
		if !strings.Contains(prompt, fact) {
			t.Fatalf("the agent reads misheard words as written ones, missing %q in:\n%s", fact, prompt)
		}
	}
}

func TestAnAgentThatDoesNotBriefItselfIsToldWhatTheTurnIsAbout(t *testing.T) {
	request := briefedRequest()
	request.VisibleContext = agentcontract.VisibleContext{Messages: []agentcontract.VisibleContextMessage{{Speaker: "Ada", Text: "QA 채널 공지 초안 봐줄래?"}}}
	request.PendingInput = agentcontract.PendingInputContext{TaskRunID: "run-1", Question: "어느 채널에 올릴까요?"}
	request.WorkspaceGuidance = []string{"Save finished documents in ~/documents/."}
	request.Prompt = "QA로"

	for _, briefing := range []Briefing{{}, {IsBriefedByAgent: true}} {
		prompt := Prompt(request, briefing)
		for _, fact := range []string{"QA 채널 공지 초안 봐줄래?", "어느 채널에 올릴까요?", "~/documents/"} {
			carries := strings.Contains(prompt, fact)
			if !briefing.IsBriefedByAgent && !carries {
				t.Fatalf("\"QA로\" answers a question the agent can only see if it is told, missing %q in:\n%s", fact, prompt)
			}
			if briefing.IsBriefedByAgent && carries {
				t.Fatalf("an agent that briefs itself would read %q twice:\n%s", fact, prompt)
			}
		}
	}
}

func TestWhatTheTurnAsksIsTheLabelledLastWordOfTheBriefing(t *testing.T) {
	request := briefedRequest()
	request.VisibleContext = agentcontract.VisibleContext{Messages: []agentcontract.VisibleContextMessage{{Speaker: "Ada", Text: "구글 워크스페이스 플러그인 깔아줘"}}}
	request.Prompt = "메시지 앱 정리해줘"

	prompt := Prompt(request, Briefing{})
	if !strings.HasSuffix(prompt, agentcontract.WhatYouAreAskedNow("메시지 앱 정리해줘")) {
		t.Fatalf("an earlier request in the history must not read as the one being asked; the current one has to close the briefing under its label:\n%s", prompt)
	}
}

func TestAnAgentThatBriefsItselfIsHandedOnlyWhatThePersonWrote(t *testing.T) {
	request := briefedRequest()
	request.HostInstruction = "Call them 샘플 님."
	request.MemoryFacts = []agentcontract.MemoryFact{{Content: "prefers short replies"}}
	request.Prompt = "테스트 중이야"

	if prompt := Prompt(request, Briefing{InstructionPrompt: "Introduce yourself only when asked.", IsBriefedByAgent: true}); prompt != "테스트 중이야" {
		t.Fatalf("an agent that holds its instructions, host instruction and memory in its own context reads them as the person's words when they are written into the prompt, got:\n%s", prompt)
	}
}
