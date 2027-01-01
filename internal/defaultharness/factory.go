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
	return factoryOver(inProcessAgent, toolCatalogPublisher)
}

func NewFactoryOverProcess(processFor ProcessFor) harnessdriver.ACPFactory {
	return func(toolCatalogPublisher acpharness.ToolCatalogPublisher) harnessdriver.Factory {
		return factoryOver(processFor, toolCatalogPublisher)
	}
}

func inProcessAgent(dependencies harnessdriver.Dependencies) acpharness.AgentProcess {
	return agentProcess{dependencies: dependencies}
}

func factoryOver(processFor ProcessFor, toolCatalogPublisher acpharness.ToolCatalogPublisher) harnessdriver.Factory {
	return func(dependencies harnessdriver.Dependencies) agentcontract.Harness {
		harness := acpharness.New(processFor(dependencies), toolCatalogPublisher, dependencies.TaskRunStore)
		harness.UseToolAudience(mcpserver.ToolAudienceBare)
		harness.UseAgentBriefingItself()
		harness.UsePromptMeta(promptMetaFor(dependencies))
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

func promptMetaFor(dependencies harnessdriver.Dependencies) func(agentcontract.AgentTurnRequest) map[string]any {
	return func(request agentcontract.AgentTurnRequest) map[string]any {
		promptMeta := map[string]any{acpagent.TurnRequestMetaKey: handedOverRequest(request)}
		if request.ExistingTaskRunID != "" {
			promptMeta[acpagent.TaskRunMetaKey] = request.ExistingTaskRunID
		}
		if dependencies.InstructionBundleLoader != nil {
			promptMeta[acpagent.InstructionBundleMetaKey] = withoutSkills(dependencies.InstructionBundleLoader())
		}
		return promptMeta
	}
}

// acp-go-sdk v0.13.5 closes the connection on a message over 10 MiB (maxBufSize in connection.go).
func withoutSkills(bundle agentcontract.InstructionBundle) agentcontract.InstructionBundle {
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
