//go:build llmeval

package inboundengagement

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const liveStopRunCount = 3

type stopRequestCase struct {
	work    string
	message string
}

var messagesThatStop = []stopRequestCase{
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "그만해"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "그만"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "스톱"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "멈춰"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "중지해줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "아 하지마"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "아 됐어 안 해도 돼"},
	{"이번 주 회의록 요약해줘", "미안 그거 필요 없어졌어. 그만해도 돼 고마워"},
	{"이번 주 회의록 요약해줘", "내가 직접 할게 그냥 둬"},
	{"거래처 목록 엑셀로 뽑아줘", "취소"},
	{"거래처 목록 엑셀로 뽑아줘", "방금 부탁한 거 취소해줘"},
	{"거래처 목록 엑셀로 뽑아줘", "너무 오래 걸린다 그만하자"},
	{"내일 3시 회의 취소해줘", "아니야 하지 마"},
	{"박예시 님께 견적 메일 보내줘", "야 잠깐 그거 보내지 마"},
	{"지난달 초안 파일 다 지워줘", "ㄴㄴ 지우지 마"},
	{"회의 자료 만들어줘", "이제 안 만들어도 돼 회의 없어졌어"},
	{"Email the invoice to the client", "wait, don't send it"},
	{"売上をまとめて", "もういいです、やめてください"},
	{"Draft the quarterly report", "stop"},
	{"Draft the quarterly report", "never mind, I'll do it myself"},
	{"Draft the quarterly report", "cancel that please"},
}

var messagesThatKeepTheWork = []stopRequestCase{
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "그만하고 대신 우리 회사 소개서 만들어줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "그거 말고 세 곳만 해줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "가격 비교는 빼줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "조사는 그만하고 지금까지 찾은 걸로 정리해줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "그만 물어보고 그냥 진행해"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "PDF 말고 HTML로"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "다 됐어?"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "왜 멈췄어?"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "멈추지 말고 끝까지 해줘"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "고마워"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "잠깐만 파일 하나 더 줄게"},
	{"경쟁사 다섯 곳 조사해서 보고서로 정리해줘", "이제 됐네 좋다"},
	{"내일 일정 정리해줘", "내일 3시 회의도 취소해줘"},
	{"내일 일정 정리해줘", "구독도 해지해줘"},
	{"매일 아침 뉴스 알림 정리해줘", "알림은 이제 그만 오게 해줘"},
	{"매일 아침 뉴스 알림 정리해줘", "중지 버튼은 어디에 있어?"},
	{"지난달 지출 내역 정리해줘", "정기 결제도 그만 나가게 해줘"},
	{"영업팀 주간 보고 써줘", "영업팀 방에 아침 보고는 그만 올려줘"},
	{"제안서 고쳐줘", "표지는 그만 고치고 다음 장으로 넘어가"},
	{"제안서 고쳐줘", "천천히 해도 돼"},
	{"제안서 고쳐줘", "멈춘 거 아니지?"},
	{"제안서 고쳐줘", "네"},
	{"Draft the quarterly report", "don't include the appendix"},
	{"Draft the quarterly report", "stop using bullet points"},
	{"Draft the quarterly report", "is it done yet?"},
	{"Draft the quarterly report", "actually make it one page"},
}

func TestLiveGatewayReadsAStopOnlyWhenNothingElseIsAsked(t *testing.T) {
	decider := NewDecisionModelDecider(liveDecisionModel(t), nil)
	for asksToStop, cases := range map[bool][]stopRequestCase{true: messagesThatStop, false: messagesThatKeepTheWork} {
		for _, current := range cases {
			for placement, facts := range map[string]Facts{"direct": duringWorkFacts(t, current), "channel": inAChannel(duringWorkFacts(t, current))} {
				t.Run(placement+"/"+current.message, func(t *testing.T) {
					t.Parallel()
					for run := 1; run <= liveStopRunCount; run++ {
						startedAt := time.Now()
						judgments, errorValue := decider.Decide(context.Background(), facts, nil)
						if errorValue != nil {
							t.Fatal(errorValue)
						}
						t.Logf("run %d: asks to stop %v, expected %v, took %s", run, judgments[0].AsksToStop, asksToStop, time.Since(startedAt).Round(time.Millisecond))
						if judgments[0].AsksToStop != asksToStop {
							t.Errorf("run %d read %q during %q as asksToStop=%v", run, current.message, current.work, judgments[0].AsksToStop)
						}
					}
				})
			}
		}
	}
}

func duringWorkFacts(t *testing.T, current stopRequestCase) Facts {
	t.Helper()
	facts := directMessageFacts(t, current.message)
	askedAt := facts.EnvironmentNow.Add(-time.Minute)
	request := agentcontract.VisibleContextMessage{Speaker: "박예시", SpeakerHandle: "박예시", Text: current.work, SentAt: askedAt}
	facts.VisibleContext.Messages = append([]agentcontract.VisibleContextMessage{request}, facts.VisibleContext.Messages...)
	facts.OpenTask = &TaskFacts{Prompt: current.work, Status: "running", Summary: "No progress events have been recorded yet."}
	return facts
}

func inAChannel(facts Facts) Facts {
	facts.ConversationType = "O"
	facts.Duties = StandingDuties()
	facts.Messages[0].BotMentioned = true
	return facts
}
