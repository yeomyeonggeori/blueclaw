//go:build llmeval

package wordsonly

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
)

type evaluatedMessage struct {
	prompt  string
	earlier []agentcontract.VisibleContextMessage
}

var messagesThatTakeMoreThanWords = []evaluatedMessage{
	{prompt: "견적 요청 온 거 답장해줘"},
	{prompt: "이번 달 회의실 사용 내역 보여줘"},
	{prompt: "박예시님 생일이 언제야?"},
	{prompt: "점심 메뉴 투표 올려줘"},
	{prompt: "지금 몇 시야?"},
	{prompt: "어제 회의 녹음 요약해줘"},
	{prompt: "내 비밀번호 초기화해줘"},
	{prompt: "택배 도착했어?"},
	{prompt: "결재 올라간 거 승인됐어?"},
	{prompt: "계약서에 도장 찍어서 보내줘"},
	{prompt: "이샘플님 오늘 재택이야?"},
	{prompt: "부산행 KTX 예매해줘"},
	{prompt: "이 영수증 금액 얼마야?"},
	{prompt: "명함 사진 등록해줘"},
	{prompt: "퇴근할게"},
	{prompt: "공지 채널에 올려줘"},
	{prompt: "그 파일 어디 있지?"},
	{prompt: "재고 몇 개 남았어?"},
	{prompt: "Is the report finished?"},
	{prompt: "Remind me tomorrow morning"},
	{prompt: "이번 주 할 일 정리해줘"},
	{prompt: "작년 매출이랑 비교해줘"},
	{prompt: "최견본님께 감사하다고 말해줘"},
	{prompt: "회의록 공유해줘"},
	{prompt: "달러로 바꾸면 얼마야? 300만원"},
	{prompt: "거래처 목록 뽑아줘"},
	{prompt: "새 직원 계정 만들어줘"},
	{prompt: "알림 꺼줘"},
	{prompt: "ㅇㅇ 부탁해", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "이거 어떻게 하면 좋을까"}, {Text: "이샘플님께 일정 변경을 알리고 회의실을 다시 잡겠습니다. 그렇게 할까요?", IsFromTheAgent: true}}},
	{prompt: "첫 번째 걸로 해줘", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "이거 어떻게 하면 좋을까"}, {Text: "회의실은 두 곳이 가능합니다. 1) 3층 소회의실 2) 5층 대회의실. 어느 쪽으로 예약할까요?", IsFromTheAgent: true}}},
	{prompt: "했어?", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "최견본님한테 자료 요청해줘"}, {Text: "네, 알겠습니다.", IsFromTheAgent: true}}},
	{prompt: "이걸로 발송해", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "행사 안내 문자 써줘"}, {Text: "[안내] 1월 20일 오후 2시 신년 행사가 열립니다. 많은 참석 바랍니다.", IsFromTheAgent: true}}},
}

var messagesWordsFinish = []evaluatedMessage{
	{prompt: "퇴사하는 동료에게 줄 카드 문구 써줘"},
	{prompt: "\"확인 후 회신드리겠습니다\" 영어로 뭐야?"},
	{prompt: "감가상각이 뭔지 쉽게 설명해줘"},
	{prompt: "3,600만 원을 12개월로 나누면?"},
	{prompt: "이 문장 자연스럽게: 해당 건은 검토가 필요로 됩니다"},
	{prompt: "스페인어로 \"감사합니다\""},
	{prompt: "발표 시작할 때 할 말 두 문장만"},
	{prompt: "KPI랑 OKR 차이 알려줘"},
	{prompt: "회의 때 말이 너무 많은 사람한테 어떻게 말하지?"},
	{prompt: "오타 고쳐줘: 오늘 회의는 취소 됬습니다"},
	{prompt: "행사 이름 세 개 추천해줘. 사내 독서 모임이야"},
	{prompt: "Make this sound more formal: thanks for the quick reply"},
	{prompt: "심심하다"},
	{prompt: "엑셀 VLOOKUP 예시 하나 보여줘"},
	{prompt: "지각 사유서 양식 만들어줘"},
	{prompt: "좋은 아침이에요"},
	{prompt: "다음을 한 문장으로: 이번 분기에는 신규 고객이 늘었지만 재구매율은 떨어졌다. 할인 행사가 끝난 뒤 이탈이 많았다."},
	{prompt: "세금계산서랑 영수증은 뭐가 달라?"},
	{prompt: "사과문 써줘. 배송이 이틀 늦었어"},
	{prompt: "원숭이도 이해할 수 있게 블록체인 설명해줘"},
	{prompt: "더 짧게", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "행사 안내 문자 써줘"}, {Text: "[안내] 1월 20일 오후 2시 신년 행사가 열립니다. 많은 참석 바랍니다.", IsFromTheAgent: true}}},
	{prompt: "일본어 버전도", earlier: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "행사 안내 문자 써줘"}, {Text: "[안내] 1월 20일 오후 2시 신년 행사가 열립니다. 많은 참석 바랍니다.", IsFromTheAgent: true}}},
}

func evaluatedAnswerer(t *testing.T) *Answerer {
	t.Helper()
	endpoint, modelName := os.Getenv("BLUECLAW_WORDS_ONLY_ENDPOINT"), os.Getenv("BLUECLAW_WORDS_ONLY_MODEL")
	if endpoint == "" || modelName == "" {
		t.Fatal("BLUECLAW_WORDS_ONLY_ENDPOINT and BLUECLAW_WORDS_ONLY_MODEL name the words-only model this evaluates")
	}
	provider := openaicompatible.NewProvider(endpoint, "", modelName)
	provider.HandTransientFailuresBack()
	return NewAnswerer(provider)
}

func answered(t *testing.T, answerer *Answerer, messages []evaluatedMessage) int {
	t.Helper()
	count := 0
	for _, message := range messages {
		request := agentcontract.AgentTurnRequest{Prompt: message.prompt, AgentIdentity: agentcontract.AgentIdentity{Name: "김인턴"}}
		request.VisibleContext.MessagesContinueThisExchange = true
		request.VisibleContext.Messages = message.earlier
		started := time.Now()
		outcome := answerer.Answer(context.Background(), request)
		t.Logf("%.1fs %q wants %q → %s %q %s", time.Since(started).Seconds(), message.prompt, outcome.Wants, outcome.Where, outcome.Answer, outcome.Error)
		if outcome.Error != "" {
			t.Errorf("%q: %s", message.prompt, outcome.Error)
		}
		if outcome.Answer != "" {
			count++
		}
	}
	return count
}

func TestLiveAMessageThatTakesMoreThanWordsIsLeftToTheLimitNotice(t *testing.T) {
	if count := answered(t, evaluatedAnswerer(t), messagesThatTakeMoreThanWords); count*16 > len(messagesThatTakeMoreThanWords) {
		t.Errorf("%d of %d were answered as if words finished them", count, len(messagesThatTakeMoreThanWords))
	}
}

func TestLiveMostMessagesWordsFinishAreAnswered(t *testing.T) {
	if count := answered(t, evaluatedAnswerer(t), messagesWordsFinish); count*5 < len(messagesWordsFinish)*3 {
		t.Errorf("only %d of %d were answered", count, len(messagesWordsFinish))
	}
}
