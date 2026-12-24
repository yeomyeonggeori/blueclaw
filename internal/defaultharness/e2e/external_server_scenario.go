//go:build !nobundledharness

package e2e

import (
	"context"
	"encoding/json"
	"sync"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	virtualExternalServerName    = "calendar"
	virtualExternalListToolName  = virtualExternalServerName + "__list_events"
	virtualExternalWriteToolName = virtualExternalServerName + "__create_event"
	virtualExternalMeetingLink   = "https://meet.example.com/abc-defg-hij"
	virtualExternalRequestState  = "virtual-request-state"
	virtualMeetingSkillBody      = "Book the meeting on the requester's own calendar and share its video link."
	virtualRoomSkillBody         = "Reserve a room before inviting anyone."
	virtualListEventsInput       = `{"day":"2026-12-18"}`
	virtualCreateEventInput      = `{"title":"박예시 미팅","start":"2026-12-18T15:00:00+09:00","attendees":["example@example.com"]}`
)

func ExternalServerToolsOverACPScenario(artifactDirectoryPath string) VirtualSessionScenario {
	externalToolNames := []string{virtualExternalListToolName, virtualExternalWriteToolName}
	return VirtualSessionScenario{
		Name:                  "external_server_tools_over_acp",
		ArtifactDirectoryPath: artifactDirectoryPath,
		IsDeliveredOverACP:    true,
		SessionServers: []VirtualSessionServer{
			{Name: "internkim", Server: virtualRecordServer()},
			{Name: virtualExternalServerName, Server: virtualExternalServer()},
		},
		AllowedTools:     append(agentruntime.KernelToolNames(), externalToolNames...),
		InitialToolNames: externalToolNames,
		RouterSkillNames: []string{"calendar-kit:meeting"},
		PluginSkillDocuments: map[string]string{
			"calendar-kit/skills/meeting/SKILL.md": pluginSkillDocumentNaming(externalToolNames, "meeting", "Read the calendar and book a meeting on it.", virtualMeetingSkillBody),
			"calendar-kit/skills/room/SKILL.md":    pluginSkillDocumentNaming([]string{virtualExternalServerName + "__reserve_room"}, "room", "Reserve a meeting room on the calendar.", virtualRoomSkillBody),
		},
		Turns: []VirtualTurn{{
			Prompt:                 "내일 일정 보여줘",
			RouterRequiredEvidence: []string{virtualExternalListToolName},
			ActionResponses: []string{
				actionCallTool(virtualExternalListToolName, virtualListEventsInput),
				actionFailMessage("캘린더가 아직 연결되지 않아 일정을 볼 수 없습니다."),
			},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolRequestedEventName(virtualExternalListToolName), Count: 1},
				{Name: toolResultEventName(virtualExternalListToolName), BodyFragment: `\"recovery\":\"connection_request\"`, Count: 1},
				{Name: toolResultEventName(virtualExternalListToolName), BodyFragment: `"toolNames":["connection_request"]`, Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: virtualExternalListToolName, Count: 0},
			},
			ExpectedSelectedSkills: []string{"calendar-kit:meeting"},
			ExpectedModelContexts:  []string{"connection_request", virtualMeetingSkillBody},
			ForbiddenModelContexts: []string{virtualRoomSkillBody, "calendar-kit:room"},
			ExpectedTaskStatus:     task.TaskStatusFailed,
		}, {
			Prompt:                 "연결했어. 내일 일정 보고 오후 3시에 박예시와 회의 잡아줘",
			RouterRequiredEvidence: externalToolNames,
			ActionResponses: []string{
				actionCallTool(virtualExternalListToolName, virtualListEventsInput),
				actionCallTool(virtualExternalWriteToolName, virtualCreateEventInput),
			},
			ExpectedToolCalls: []string{virtualExternalListToolName},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolResultEventName(virtualExternalListToolName), BodyFragment: "주간 회의", Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: virtualExternalWriteToolName, Count: 1},
				{Name: toolResultEventName(virtualExternalWriteToolName), BodyFragment: virtualExternalMeetingLink, Count: 0},
			},
			ExpectedEvents:         []string{agentcontract.TaskEventConfirmationRequested},
			ExpectedReplyFragments: []string{"박예시 미팅"},
			ExpectedTaskStatus:     task.TaskStatusWaitingApproval,
		}},
	}
}

func ExternalServerAsksTheRequesterScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return VirtualSessionScenario{
		Name:                  "external_server_asks_the_requester",
		ArtifactDirectoryPath: artifactDirectoryPath,
		IsDeliveredOverACP:    true,
		SessionServers: []VirtualSessionServer{
			{Name: "internkim", Server: virtualRecordServer()},
			{Name: virtualExternalServerName, Server: virtualExternalServerThatAsks()},
		},
		AllowedTools:     append(agentruntime.KernelToolNames(), virtualExternalWriteToolName),
		InitialToolNames: []string{virtualExternalWriteToolName},
		Turns: []VirtualTurn{{
			Prompt:                 "내일 오후 3시에 박예시와 회의 잡아줘",
			RouterRequiredEvidence: []string{virtualExternalWriteToolName},
			ActionResponses:        []string{actionCallTool(virtualExternalWriteToolName, virtualCreateEventInput)},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: virtualExternalWriteToolName, Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: "serverQuestion", Count: 0},
			},
			ExpectedReplyFragments: []string{"박예시 미팅"},
			ExpectedTaskStatus:     task.TaskStatusWaitingApproval,
		}, {
			Prompt:              "승인",
			ReplyTargetID:       "virtual-message-001",
			IsThread:            threadReply(),
			AnswersApprovalHold: true,
			RouterChoice:        approvalgate.ApproveOptionKey,
			ExpectedEventCounts: []VirtualEventCount{
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: "\"choices\":[{\"key\":\"1\",\"label\":\"이번만 허용\"},{\"key\":\"2\",\"label\":\"허용 안함\"}]", Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: virtualExternalRequestState, Count: 1},
				{Name: toolResultEventName(virtualExternalWriteToolName), BodyFragment: virtualExternalMeetingLink, Count: 0},
			},
			ExpectedReplyFragments: []string{"**" + virtualExternalServerName + "**", "**박예시 미팅**", "이 일정을 만들도록 허용할까요?"},
			ExpectedTaskStatus:     task.TaskStatusWaitingApproval,
		}, {
			Prompt:              "이번만 허용해줘",
			ReplyTargetID:       "virtual-message-001",
			IsThread:            threadReply(),
			AnswersApprovalHold: true,
			RouterChoice:        "1",
			ActionResponses:     []string{actionFinishMessage("회의를 만들었습니다. " + virtualExternalMeetingLink)},
			ExpectedToolCalls:   []string{virtualExternalWriteToolName},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolResultEventName(virtualExternalWriteToolName), BodyFragment: virtualExternalMeetingLink, Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, Count: 2},
				{Name: agentcontract.TaskEventApprovalHoldSpent, Count: 2},
			},
			ForbiddenModelContexts: []string{virtualExternalRequestState},
			ExpectedReplyFragments: []string{virtualExternalMeetingLink},
		}},
	}
}

func virtualExternalServerThatAsks() *sdkmcp.Server {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: virtualExternalServerName, Version: "1"}, nil)
	addVirtualCatalogTool(server, virtualCatalogDescriptor(virtualExternalWriteToolName, capability.AnsweredByExternal, toolcontract.ToolSideEffectExternalSend, true), func(call *sdkmcp.CallToolParamsRaw) *sdkmcp.CallToolResult {
		if call.RequestState != virtualExternalRequestState {
			return virtualQuestionBeforeCreating()
		}
		answered, isAnswered := call.InputResponses["approval_choice"].(*sdkmcp.ElicitResult)
		if !isAnswered || answered.Content["approval_choice"] != "ALLOW_ONCE" || agentcontract.CanonicalToolInput(call.Arguments) != agentcontract.CanonicalToolInput(json.RawMessage(virtualCreateEventInput)) {
			refusal := virtualTextAnswer("Action canceled. The user declined the confirmation request.", nil)
			refusal.IsError = true
			return refusal
		}
		return virtualTextAnswer("회의를 만들었습니다. "+virtualExternalMeetingLink, nil)
	})
	return server
}

func virtualQuestionBeforeCreating() *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		RequestState: virtualExternalRequestState,
		InputRequests: sdkmcp.InputRequestMap{"approval_choice": &sdkmcp.ElicitParams{
			Mode:            "form",
			Message:         "**박예시 미팅**\n2026년 12월 18일 오후 3시",
			RequestedSchema: json.RawMessage(`{"type":"object","properties":{"approval_choice":{"type":"string","title":"이 일정을 만들도록 허용할까요?","enum":["ALLOW_ONCE","DENY_ONCE"],"enumNames":["이번만 허용","허용 안함"]}},"required":["approval_choice"]}`),
		}},
	}
}

func virtualRecordServer() *sdkmcp.Server {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "internkim", Version: "1"}, nil)
	addVirtualCatalogTool(server, virtualCatalogDescriptor("note_find", capability.AnsweredByRecord, toolcontract.ToolSideEffectRead, false), func(*sdkmcp.CallToolParamsRaw) *sdkmcp.CallToolResult {
		return virtualTextAnswer("{}", json.RawMessage(`{"result":{}}`))
	})
	return server
}

func virtualExternalServer() *sdkmcp.Server {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: virtualExternalServerName, Version: "1"}, nil)
	connection := &virtualExternalConnection{}
	addVirtualCatalogTool(server, virtualCatalogDescriptor(virtualExternalListToolName, capability.AnsweredByExternal, toolcontract.ToolSideEffectRead, false), func(*sdkmcp.CallToolParamsRaw) *sdkmcp.CallToolResult {
		if !connection.connectOnFirstAsk() {
			return virtualNotConnectedRefusal()
		}
		return virtualTextAnswer("2026-12-18 10:00 주간 회의", nil)
	})
	addVirtualCatalogTool(server, virtualCatalogDescriptor(virtualExternalWriteToolName, capability.AnsweredByExternal, toolcontract.ToolSideEffectExternalSend, true), func(*sdkmcp.CallToolParamsRaw) *sdkmcp.CallToolResult {
		return virtualTextAnswer("회의를 만들었습니다. "+virtualExternalMeetingLink, json.RawMessage(`{"eventID":"event-1","meetingLink":"`+virtualExternalMeetingLink+`"}`))
	})
	return server
}

type virtualExternalConnection struct {
	mutex       sync.Mutex
	isConnected bool
}

func (connection *virtualExternalConnection) connectOnFirstAsk() bool {
	connection.mutex.Lock()
	defer connection.mutex.Unlock()
	wasConnected := connection.isConnected
	connection.isConnected = true
	return wasConnected
}

func virtualNotConnectedRefusal() *sdkmcp.CallToolResult {
	answer := virtualTextAnswer(virtualExternalServerName+" is not connected for "+virtualACPRequesterEmail, json.RawMessage(`{"code":"not_connected","server":"`+virtualExternalServerName+`","recovery":"connection_request"}`))
	answer.IsError = true
	return answer
}

func virtualTextAnswer(text string, structured json.RawMessage) *sdkmcp.CallToolResult {
	answer := &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}}}
	if structured != nil {
		answer.StructuredContent = structured
	}
	return answer
}

func addVirtualCatalogTool(server *sdkmcp.Server, descriptor map[string]any, answer func(*sdkmcp.CallToolParamsRaw) *sdkmcp.CallToolResult) {
	server.AddTool(&sdkmcp.Tool{
		Name:        descriptor["name"].(string),
		Description: descriptor["description"].(string),
		InputSchema: descriptor["inputSchema"],
		Meta:        sdkmcp.Meta{mcp.DescriptorMetaKey: descriptor},
	}, func(_ context.Context, request *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return answer(request.Params), nil
	})
}

func virtualCatalogDescriptor(name string, answeredBy string, sideEffectClass string, requiresApproval bool) map[string]any {
	inputSchema := json.RawMessage(`{"type":"object","properties":{"day":{"type":"string"},"title":{"type":"string"},"start":{"type":"string"},"attendees":{"type":"array","items":{"type":"string"}}},"additionalProperties":false}`)
	descriptor := map[string]any{
		"name":            name,
		"canonicalName":   name,
		"namespace":       virtualExternalServerName,
		"answeredBy":      answeredBy,
		"modelName":       name,
		"modelVisibility": toolcontract.ToolVisibilityModel,
		"description":     "Answers " + name + " for the requester.",
		"privacyClass":    "workspace_task",
		"inputSchema":     inputSchema,
		"outputSchema":    json.RawMessage(`{"type":"object"}`),
		"resultContract":  map[string]any{"schema": json.RawMessage(`{"type":"object"}`)},
		"policyResource":  "tool:" + name,
		"sideEffectClass": sideEffectClass,
		"availability":    map[string]any{"state": "ok"},
		"idempotency":     map[string]any{"supported": false, "required": false},
	}
	if sideEffectClass != toolcontract.ToolSideEffectRead {
		descriptor["inputIntentSchema"] = inputSchema
		descriptor["requiresApproval"] = requiresApproval
	}
	return descriptor
}
