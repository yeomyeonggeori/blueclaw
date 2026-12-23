package connectors

import (
	"context"
	"sync"

	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract/harnesstest"
)

type scriptedGatewayDecider struct {
	addressing          inboundengagement.AddressingDecision
	relatesToActiveTask bool
	stopPrompt          string
	rememberLayer       memory.Scope
	judgedRules         []inboundengagement.JudgedRuleVerdict
	errorValue          error

	mutex     sync.Mutex
	callCount int
	requests  []inboundengagement.Facts
}

func (decider *scriptedGatewayDecider) Decide(_ context.Context, facts inboundengagement.Facts, _ agentcontract.LLMCallObserver) ([]inboundengagement.Judgment, error) {
	decider.mutex.Lock()
	defer decider.mutex.Unlock()
	decider.callCount++
	decider.requests = append(decider.requests, facts)
	if decider.errorValue != nil {
		return nil, decider.errorValue
	}
	judgments := judgmentsFor(facts, decider.addressing, decider.relatesToActiveTask)
	for index := range judgments {
		judgments[index].AsksToStop = facts.OpenTask != nil && decider.stopPrompt != "" && facts.Messages[index].Prompt == decider.stopPrompt
		judgments[index].RememberLayer = decider.rememberLayer
		judgments[index].JudgedRules = decider.judgedRules
	}
	return judgments, nil
}

func (decider *scriptedGatewayDecider) FitsBurstBudget(inboundengagement.Facts) bool {
	return true
}

func (decider *scriptedGatewayDecider) calls() int {
	decider.mutex.Lock()
	defer decider.mutex.Unlock()
	return decider.callCount
}

func (decider *scriptedGatewayDecider) lastFacts() inboundengagement.Facts {
	decider.mutex.Lock()
	defer decider.mutex.Unlock()
	return decider.requests[len(decider.requests)-1]
}

func (decider *scriptedGatewayDecider) decidedPrompt(prompt string) (inboundengagement.Facts, bool) {
	decider.mutex.Lock()
	defer decider.mutex.Unlock()
	for _, facts := range decider.requests {
		for _, message := range facts.Messages {
			if message.Prompt == prompt {
				return facts, true
			}
		}
	}
	return inboundengagement.Facts{}, false
}

func judgmentsFor(facts inboundengagement.Facts, addressing inboundengagement.AddressingDecision, relatesToActiveTask bool) []inboundengagement.Judgment {
	judgments := []inboundengagement.Judgment{}
	for _, message := range facts.Messages {
		judgment := inboundengagement.Judgment{MessageID: message.MessageID, Addressing: addressing}
		if facts.OpenTask != nil || facts.FinishedTask != nil {
			judgment.HasRelatesToActiveTask = true
			judgment.RelatesToActiveTask = relatesToActiveTask
		}
		judgments = append(judgments, judgment)
	}
	return judgments
}

type scriptedHarness struct {
	*harnesstest.Harness
	AddressingDecision   inboundengagement.AddressingDecision
	IsActiveTaskFollowUp bool
}

type harnessGatewayDecider struct {
	harness agentcontract.Harness
}

func harnessGateway(harness agentcontract.Harness) harnessGatewayDecider {
	return harnessGatewayDecider{harness: harness}
}

func (decider harnessGatewayDecider) Decide(_ context.Context, facts inboundengagement.Facts, _ agentcontract.LLMCallObserver) ([]inboundengagement.Judgment, error) {
	scripted, isScripted := decider.harness.(*scriptedHarness)
	if !isScripted {
		return judgmentsFor(facts, addressedToBot(), false), nil
	}
	return judgmentsFor(facts, scriptedAddressingOrAddressedToBot(scripted.AddressingDecision), scripted.IsActiveTaskFollowUp), nil
}

func scriptedAddressingOrAddressedToBot(addressing inboundengagement.AddressingDecision) inboundengagement.AddressingDecision {
	if addressing.Target == "" {
		return addressedToBot()
	}
	return addressing
}

func addressedToBot() inboundengagement.AddressingDecision {
	return inboundengagement.AddressingDecision{Target: inboundengagement.AddressingTargetBot, ShouldRespond: true}
}

func (decider harnessGatewayDecider) FitsBurstBudget(inboundengagement.Facts) bool {
	return true
}
