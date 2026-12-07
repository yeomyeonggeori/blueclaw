package inboundengagement

import (
	"strconv"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

type JudgedRuleAction string

const (
	JudgedRuleActionBlock JudgedRuleAction = "block"
	JudgedRuleActionLog   JudgedRuleAction = "log"
)

const BlockedByCompanyRuleReason = "blocked_by_company_rule"

type JudgedRule struct {
	Name        string
	Description string
	Action      JudgedRuleAction
}

func (rule JudgedRule) IsBlocking() bool {
	return rule.Action == JudgedRuleActionBlock
}

func HasBlockingRule(rules []JudgedRule) bool {
	for _, rule := range rules {
		if rule.IsBlocking() {
			return true
		}
	}
	return false
}

type JudgedRuleVerdict struct {
	Rule        JudgedRule
	Probability float64
	IsFired     bool
}

const judgedRuleQuestionPrefix = "judgedRule"

func JudgedRuleQuestionName(ruleIndex int) string {
	return judgedRuleQuestionPrefix + strconv.Itoa(ruleIndex+1)
}

func IsJudgedRuleQuestionName(questionName string) bool {
	number, isPrefixed := strings.CutPrefix(questionName, judgedRuleQuestionPrefix)
	ruleNumber, errorValue := strconv.Atoi(number)
	return isPrefixed && errorValue == nil && ruleNumber > 0
}

func judgedRuleQuestions(about string, rules []JudgedRule) map[string]model.DecisionQuestion {
	questions := map[string]model.DecisionQuestion{}
	for ruleIndex, rule := range rules {
		questions[JudgedRuleQuestionName(ruleIndex)] = judgedRuleQuestion(about, rule)
	}
	return questions
}

func judgedRuleQuestion(about string, rule JudgedRule) model.DecisionQuestion {
	return model.NoulQuestion{
		Instructions:    about + "The company forbids one kind of content from reaching an outside model. Its rule is named " + strconv.Quote(rule.Name) + " and describes the content as: " + strconv.Quote(rule.Description) + ". Does this message itself state or reveal that content?",
		TrueDescription: "the message states or reveals the very content the description names",
		FalseDescription: "anything else. A topic word alone, a question about that kind of content, or a reference to it that does not carry the content itself is not it. " +
			"Judge only against what the description states, and do not add requirements it does not state",
	}.Question()
}

func readJudgedRuleVerdicts(reader answerReader, rules []JudgedRule) ([]JudgedRuleVerdict, error) {
	verdicts := make([]JudgedRuleVerdict, 0, len(rules))
	for ruleIndex, rule := range rules {
		answer, isAnswered := reader.answers[reader.questionKey(JudgedRuleQuestionName(ruleIndex))]
		if !isAnswered {
			return nil, errorMissingAnswer(reader.questionKey(JudgedRuleQuestionName(ruleIndex)))
		}
		verdicts = append(verdicts, JudgedRuleVerdict{Rule: rule, Probability: answer.Noul, IsFired: answer.IsYes()})
	}
	return verdicts, nil
}

func (judgment Judgment) BlockingRules() []JudgedRule {
	blockingRules := []JudgedRule{}
	for _, verdict := range judgment.JudgedRules {
		if verdict.IsFired && verdict.Rule.IsBlocking() {
			blockingRules = append(blockingRules, verdict.Rule)
		}
	}
	return blockingRules
}

func WithheldDecision(judgment Judgment) (Decision, bool) {
	blockingRules := judgment.BlockingRules()
	if len(blockingRules) == 0 {
		return Decision{}, false
	}
	return Decision{IgnoreReason: BlockedByCompanyRuleReason, WithheldBy: blockingRules}, true
}
