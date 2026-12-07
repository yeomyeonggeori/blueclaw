package inboundengagement

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

var contractAmountRule = JudgedRule{Name: "계약 금액", Description: "미공개 계약 금액", Action: JudgedRuleActionBlock}

var customerNameRule = JudgedRule{Name: "고객사 이름", Description: "계약 전 고객사의 이름", Action: JudgedRuleActionLog}

func withJudgedRules(facts Facts, rules ...JudgedRule) Facts {
	facts.JudgedRules = rules
	return facts
}

func TestEveryMessageIsAskedAboutEveryJudgedRuleInTheSameDecision(t *testing.T) {
	decisionModel := defaultAnswers()

	decideWith(t, decisionModel, withJudgedRules(messageFacts("D", false, "첫째", "둘째"), contractAmountRule, customerNameRule))

	if len(decisionModel.requests) != 1 {
		t.Fatalf("judged rules took %d decision calls, expected them batched into the one intake decision", len(decisionModel.requests))
	}
	asked := decisionModel.askedQuestionNames()
	for _, expected := range []string{"m1.judgedRule1", "m1.judgedRule2", "m2.judgedRule1", "m2.judgedRule2"} {
		if !slices.Contains(asked, expected) {
			t.Fatalf("expected %s among the questions, got %v", expected, asked)
		}
	}
	if !AsksOnlyGatewayQuestions(decisionModel.requests[0].Questions) {
		t.Fatal("the judged rule questions made the request unrecognizable as a gateway decision, so every stand-in would refuse it")
	}
}

func TestAJudgedRuleQuestionNamesTheRuleAndForbidsInventingRequirements(t *testing.T) {
	request := newDecisionRequest(withJudgedRules(messageFacts("D", false, "안녕"), contractAmountRule))

	question, isAsked := request.Questions["m1."+JudgedRuleQuestionName(0)]
	if !isAsked || question.Type != model.DecisionQuestionTypeNoul {
		t.Fatalf("expected a noul question for the rule, got %+v", request.Questions)
	}
	document, _ := json.Marshal(question)
	for _, expected := range []string{"계약 금액", "미공개 계약 금액", "A topic word alone", "do not add requirements it does not state"} {
		if !strings.Contains(string(document), expected) {
			t.Fatalf("expected the rule question to say %q, got %s", expected, document)
		}
	}
}

func TestACompanyWithoutJudgedRulesIsAskedNothingAboutThem(t *testing.T) {
	decisionModel := defaultAnswers()

	decideWith(t, decisionModel, messageFacts("D", false, "안녕"))

	for _, name := range decisionModel.askedQuestionNames() {
		if strings.Contains(name, "judgedRule") {
			t.Fatalf("a company with no rules was asked %s", name)
		}
	}
}

func TestEachJudgedRuleIsReadWithItsProbability(t *testing.T) {
	decisionModel := defaultAnswers()
	decisionModel.noul[JudgedRuleQuestionName(0)] = 0.92
	decisionModel.noul[JudgedRuleQuestionName(1)] = 0.2

	judgments := decideWith(t, decisionModel, withJudgedRules(messageFacts("D", false, "A사 계약 금액은 37억입니다"), contractAmountRule, customerNameRule))

	verdicts := judgments[0].JudgedRules
	if len(verdicts) != 2 {
		t.Fatalf("expected a verdict per rule, got %+v", verdicts)
	}
	if verdicts[0].Rule != contractAmountRule || verdicts[0].Probability != 0.92 || !verdicts[0].IsFired {
		t.Fatalf("expected the contract amount rule to fire at 0.92, got %+v", verdicts[0])
	}
	if verdicts[1].Rule != customerNameRule || verdicts[1].Probability != 0.2 || verdicts[1].IsFired {
		t.Fatalf("expected the customer name rule not to fire at 0.2, got %+v", verdicts[1])
	}
}

func TestAJudgedRuleLeftUnansweredFailsTheDecision(t *testing.T) {
	facts := withJudgedRules(messageFacts("D", false, "안녕"), contractAmountRule)
	answers := map[string]model.DecisionAnswer{
		"m1." + QuestionShouldRespond: {Type: model.DecisionQuestionTypeNoul, Noul: 1},
		"m1." + QuestionWork:          {Type: model.DecisionQuestionTypeChoice, Choice: "none"},
		"m1." + QuestionReaction:      {Type: model.DecisionQuestionTypeChoice, Choice: ReactionOptionNone, Probabilities: map[string]float64{ReactionOptionNone: 1}},
	}

	if _, errorValue := NewDecisionModelDecider(nil, nil).readJudgments(facts, answers); errorValue == nil {
		t.Fatal("a rule the decision never answered was read as not fired")
	}
}

func TestTheBurstBudgetCountsTheJudgedRuleQuestions(t *testing.T) {
	decider := NewDecisionModelDecider(defaultAnswers(), nil)
	facts := messageFacts("D", false, "첫째", "둘째", "셋째", "넷째")
	if !decider.FitsBurstBudget(facts) {
		t.Fatal("four short messages should fit the burst budget")
	}
	longRule := JudgedRule{Name: "긴 규칙", Description: strings.Repeat("가", burstRequestByteBudget/8), Action: JudgedRuleActionBlock}

	if decider.FitsBurstBudget(withJudgedRules(facts, longRule)) {
		t.Fatal("a rule repeated on every message counted nothing toward the burst budget")
	}
}

func blockedJudgment(rememberLayer memory.Scope) Judgment {
	return Judgment{
		Addressing:    AddressingDecision{Target: AddressingTargetBot, ShouldRespond: true, ReactionEmoji: "eyes"},
		RememberLayer: rememberLayer,
		JudgedRules: []JudgedRuleVerdict{
			{Rule: contractAmountRule, Probability: 0.9, IsFired: true},
			{Rule: customerNameRule, Probability: 0.8, IsFired: true},
		},
	}
}

func TestAMessageABlockRuleFiredOnIsNeitherLaunchedNorReactedToNorRemembered(t *testing.T) {
	decision := resolveJudgment(context.Background(), directRequest(), blockedJudgment(memory.PersonScope("person-1")))

	if decision.ShouldLaunch || decision.ReactionEmoji != "" || decision.RememberLayer != (memory.Scope{}) {
		t.Fatalf("a blocked message was still acted on: %+v", decision)
	}
	if decision.IgnoreReason != BlockedByCompanyRuleReason {
		t.Fatalf("expected the reason %q, got %q", BlockedByCompanyRuleReason, decision.IgnoreReason)
	}
	if !slices.Equal(decision.WithheldBy, []JudgedRule{contractAmountRule}) {
		t.Fatalf("expected only the block rule to be named, got %+v", decision.WithheldBy)
	}
}

func TestALogRuleFiringChangesNothingAboutTheDecision(t *testing.T) {
	judgment := Judgment{
		Addressing:  AddressingDecision{Target: AddressingTargetBot, ShouldRespond: true},
		JudgedRules: []JudgedRuleVerdict{{Rule: customerNameRule, Probability: 0.95, IsFired: true}},
	}

	decision := resolveJudgment(context.Background(), directRequest(), judgment)

	if !decision.ShouldLaunch || decision.IgnoreReason != "" || len(decision.WithheldBy) != 0 {
		t.Fatalf("a log rule changed the decision: %+v", decision)
	}
}

func TestABlockRuleThatDidNotFireChangesNothing(t *testing.T) {
	judgment := Judgment{
		Addressing:  AddressingDecision{Target: AddressingTargetBot, ShouldRespond: true},
		JudgedRules: []JudgedRuleVerdict{{Rule: contractAmountRule, Probability: 0.3}},
	}

	if decision := resolveJudgment(context.Background(), directRequest(), judgment); !decision.ShouldLaunch {
		t.Fatalf("a block rule that did not fire stopped the message: %+v", decision)
	}
}
