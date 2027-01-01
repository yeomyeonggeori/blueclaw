//go:build !nobundledharness

package defaultharness

import (
	acp "github.com/coder/acp-go-sdk"
	"github.com/yeomyeonggeori/blueclaw/internal/acpharness"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessdriver"
	"github.com/yeomyeonggeori/blueclaw/internal/mcpserver"
	"github.com/yeomyeonggeori/bluecollar/acpagent"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type ProcessFor func(dependencies harnessdriver.Dependencies) acpharness.AgentProcess

func NewFactory(toolCatalogPublisher acpharness.ToolCatalogPublisher) harnessdriver.Factory {
	return factoryOver(inProcessAgent, toolCatalogPublisher, withoutSkills)
}

func NewFactoryOverProcess(processFor ProcessFor) harnessdriver.ACPFactory {
	return func(toolCatalogPublisher acpharness.ToolCatalogPublisher) harnessdriver.Factory {
		return factoryOver(processFor, toolCatalogPublisher, withSkillsOffered)
	}
}

func inProcessAgent(dependencies harnessdriver.Dependencies) acpharness.AgentProcess {
	return agentProcess{dependencies: dependencies}
}

func factoryOver(processFor ProcessFor, toolCatalogPublisher acpharness.ToolCatalogPublisher, bundleFor bundleForTurn) harnessdriver.Factory {
	return func(dependencies harnessdriver.Dependencies) agentcontract.Harness {
		harness := acpharness.New(processFor(dependencies), toolCatalogPublisher, dependencies.TaskRunStore)
		harness.UseToolAudience(mcpserver.ToolAudienceBare)
		harness.UseAgentBriefingItself()
		harness.UsePromptMeta(promptMetaFor(dependencies, bundleFor))
		harness.UseCheckpointMarker(acpagent.CheckpointMetaKey)
		harness.UseTurnResultMeta(acpagent.TurnResultMetaKey)
		harness.UseLedgerExchange(skippedLedgerEventNames(dependencies))
		harness.UseSteerExtension(acpagent.SteerMethod, steerNotification)
		return harness
	}
}

func steerNotification(sessionID acp.SessionId, steer acpharness.SteerRequest) any {
	return acpagent.SteerNotification{SessionID: sessionID, Instruction: steer.Instruction, Reason: steer.Reason, MessageID: steer.MessageID}
}

func promptMetaFor(dependencies harnessdriver.Dependencies, bundleFor bundleForTurn) func(agentcontract.AgentTurnRequest) map[string]any {
	return func(request agentcontract.AgentTurnRequest) map[string]any {
		promptMeta := map[string]any{acpagent.TurnRequestMetaKey: handedOverRequest(request)}
		if request.ExistingTaskRunID != "" {
			promptMeta[acpagent.TaskRunMetaKey] = request.ExistingTaskRunID
		}
		if dependencies.InstructionBundleLoader != nil {
			promptMeta[acpagent.InstructionBundleMetaKey] = bundleFor(dependencies.InstructionBundleLoader(), request)
		}
		return promptMeta
	}
}

type bundleForTurn func(bundle agentcontract.InstructionBundle, request agentcontract.AgentTurnRequest) agentcontract.InstructionBundle

func withSkillsOffered(bundle agentcontract.InstructionBundle, request agentcontract.AgentTurnRequest) agentcontract.InstructionBundle {
	bundle.Skills = request.AvailableSkills
	return bundle
}

// acp-go-sdk v0.13.5 closes the connection on a message over 10 MiB (maxBufSize in connection.go).
func withoutSkills(bundle agentcontract.InstructionBundle, _ agentcontract.AgentTurnRequest) agentcontract.InstructionBundle {
	bundle.Skills = nil
	return bundle
}

func handedOverRequest(request agentcontract.AgentTurnRequest) agentcontract.AgentTurnRequest {
	request.ToolSet = nil
	request.AvailableSkills = nil
	request.PinnedToolNames = nil
	request.InstructionPrompt = ""
	request.InstructionSources = nil
	request.CarriedOutCalls = nil
	request.InputParts = partsWithoutImages(request.InputParts)
	return request
}

func partsWithoutImages(parts []agentcontract.AgentPart) []agentcontract.AgentPart {
	kept := []agentcontract.AgentPart{}
	for _, part := range parts {
		if part.Type != agentcontract.AgentPartTypeImage {
			kept = append(kept, part)
		}
	}
	return kept
}

func skippedLedgerEventNames(dependencies harnessdriver.Dependencies) []string {
	skippedNames := []string{}
	if dependencies.LLMCallRepository != nil {
		skippedNames = append(skippedNames, agentcontract.TaskEventLLMCall)
	}
	return skippedNames
}

func NewToolSelector(decisionModel model.DecisionModel) agentcontract.ToolSelector {
	return acpagent.NewToolSelector(decisionModel)
}
