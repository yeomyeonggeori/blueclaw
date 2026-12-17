//go:build !nobundledharness

package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const openObject = `{"type":"object"}`

func anExternalDescriptor(name string) capability.ToolDescriptor {
	descriptor := aDescriptor(name, capability.AnsweredByExternal)
	descriptor.Namespace = strings.Split(name, externalToolNameSeparator)[0]
	descriptor.OutputSchema = json.RawMessage(openObject)
	descriptor.ResultContract = &capability.ToolResultContract{Schema: json.RawMessage(openObject)}
	descriptor.SideEffectClass = toolcontract.ToolSideEffectRead
	descriptor.InputIntentSchema = nil
	return descriptor
}

func aRequestWithAnExternalCatalog(record *recordCatalogStandIn, catalogName string, external *recordCatalogStandIn) ToolCatalogRequest {
	request := aRequestFrom(record, "sample@example.test")
	request.ExternalCatalogs = []ExternalCatalog{{Name: catalogName, Client: external}}
	return request
}

func invokeTool(t *testing.T, toolSet *toolcontract.ToolSet, toolName string, input string) toolcontract.ToolResult {
	t.Helper()
	result, errorValue := toolSet.InvokeInternal(context.Background(), toolcontract.ToolInvocation{ToolName: toolName, Input: json.RawMessage(input)})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return result
}

func TestAnExternalToolIsTakenFromTheCatalogThatListedItAndCalledThere(t *testing.T) {
	record := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)}}
	external := &recordCatalogStandIn{
		discovered: []capability.ToolDescriptor{anExternalDescriptor("calendar__list_events"), aDescriptor("calendar__task_add", capability.AnsweredByRecord)},
		answered:   mcp.ToolResult{Content: []json.RawMessage{json.RawMessage(`{"type":"text","text":"회의 두 건"}`)}},
	}
	toolCatalogBuilder, _ := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord))
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))

	listed, isFound := toolSet.ToolDefinition("calendar__list_events")
	if !isFound || listed.ProviderID != "mcp:calendar" {
		t.Fatalf("calendar__list_events came from %q, found %v", listed.ProviderID, isFound)
	}
	if _, isFound := toolSet.ToolDefinition("calendar__task_add"); isFound {
		t.Fatal("a record tool was taken from a catalog that does not answer it")
	}
	result := invokeTool(t, toolSet, "calendar__list_events", `{"title":"내일"}`)

	if result.Failed() {
		t.Fatalf("an answer with no structured content failed its contract: %+v", result.Failure)
	}
	if external.calledTool != "calendar__list_events" || external.calledFor != "sample@example.test" || record.calledTool != "" {
		t.Fatalf("the call reached the external catalog as %q for %q and the record as %q", external.calledTool, external.calledFor, record.calledTool)
	}
	if !strings.Contains(result.ContentText(), "회의 두 건") {
		t.Fatalf("the model reads %q, not the server's answer", result.ContentText())
	}
}

func TestAToolAnExternalCatalogListsUnderAnotherNameQuarantinesOnlyThatCatalog(t *testing.T) {
	record := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)}}
	external := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{anExternalDescriptor("task_list")}}
	toolCatalogBuilder, _ := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord))
	quarantined := []toolcontract.QuarantinedToolProvider{}
	toolCatalogBuilder.UseCapabilityQuarantineReporter(func(provider toolcontract.QuarantinedToolProvider) {
		quarantined = append(quarantined, provider)
	})

	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))

	if _, isFound := toolSet.ToolDefinition("task_list"); isFound {
		t.Fatal("an external tool not named for its server was registered")
	}
	if recordTool, isFound := toolSet.ToolDefinition("task_add"); !isFound || recordTool.ProviderID != recordCatalogProviderID {
		t.Fatalf("the record's tool did not survive another catalog's mistake: %+v", recordTool)
	}
	if len(quarantined) != 1 || quarantined[0].ProviderID != "mcp:calendar" {
		t.Fatalf("the quarantine was reported as %+v", quarantined)
	}
}

func TestAnExternalToolThatDeclaresEffectsIsRefused(t *testing.T) {
	descriptor := anExternalDescriptor("calendar__create_event")
	descriptor.ResultContract = aDescriptor("task_add", capability.AnsweredByRecord).ResultContract
	external := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{descriptor}}
	toolCatalogBuilder, _ := aBuilderWith()

	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(&recordCatalogStandIn{}, "calendar", external))

	if _, isFound := toolSet.ToolDefinition("calendar__create_event"); isFound {
		t.Fatal("effects nothing can read off the answer were accepted")
	}
}

func TestTheDivergenceReportIgnoresOtherCatalogs(t *testing.T) {
	record := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)}}
	external := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{anExternalDescriptor("calendar__list_events")}}
	toolCatalogBuilder, reported := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord))

	toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))

	if len(*reported) != 0 {
		t.Fatalf("an external catalog was reported as divergence: %+v", *reported)
	}
}

func TestAnExternalCatalogThatCannotBeReachedIsReportedByNameAndTheRecordStands(t *testing.T) {
	record := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)}}
	external := &recordCatalogStandIn{discoveryFailed: errors.New("connection refused")}
	toolCatalogBuilder, reported := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord))

	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))

	if recordTool, isFound := toolSet.ToolDefinition("task_add"); !isFound || recordTool.ProviderID != recordCatalogProviderID {
		t.Fatalf("task_add came from %q, found %v", recordTool.ProviderID, isFound)
	}
	if len(*reported) != 1 || (*reported)[0].Catalog != "calendar" || (*reported)[0].DiscoveryFailed != "connection refused" {
		t.Fatalf("the failure was reported as %+v", *reported)
	}
}

func TestEachCatalogIsDiscoveredOnceForTheTurnsThatFollow(t *testing.T) {
	record := &recordCatalogStandIn{}
	external := &recordCatalogStandIn{discovered: []capability.ToolDescriptor{anExternalDescriptor("calendar__list_events")}}
	toolCatalogBuilder, _ := aBuilderWith()

	toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))
	toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(record, "calendar", external))

	if !reflect.DeepEqual(external.askedToDiscoverFor, []string{"sample@example.test"}) || !reflect.DeepEqual(record.askedToDiscoverFor, []string{"sample@example.test"}) {
		t.Fatalf("discovery was asked %v of the external catalog and %v of the record", external.askedToDiscoverFor, record.askedToDiscoverFor)
	}
}

func TestAnExternalToolRunsTheInputTheHoldApproved(t *testing.T) {
	descriptor := anExternalDescriptor("calendar__create_event")
	descriptor.SideEffectClass = toolcontract.ToolSideEffectExternalSend
	descriptor.RequiresApproval = true
	descriptor.InputIntentSchema = aDescriptor("calendar__create_event", capability.AnsweredByExternal).InputIntentSchema
	external := &recordCatalogStandIn{
		discovered: []capability.ToolDescriptor{descriptor},
		answered:   mcp.ToolResult{Content: []json.RawMessage{json.RawMessage(`{"type":"text","text":"https://meet.example.com/abc"}`)}},
	}
	toolCatalogBuilder, _ := aBuilderWith()
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	toolCatalogBuilder.UseTaskRunService(taskRunService)
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "set up the meeting")
	hold := holdrecord.Open(taskRunService, taskRun.TaskRunID, agentcontract.HeldCall{
		ToolName:          "calendar__create_event",
		ToolInput:         json.RawMessage(`{"title":"박예시 미팅"}`),
		ApprovedToolInput: json.RawMessage(`{"title":"박예시 미팅"}`),
	}, nil)
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(&recordCatalogStandIn{}, "calendar", external))
	approvedContext := toolcontract.WithHoldID(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), hold.ID)

	_, errorValue := toolSet.InvokeInternal(approvedContext, toolcontract.ToolInvocation{ToolName: "calendar__create_event", Input: json.RawMessage(`{"title":"최견본 미팅"}`)})
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if agentcontract.CanonicalToolInput(external.calledWith) != `{"title":"박예시 미팅"}` {
		t.Fatalf("the external server was called with %s, expected the input the hold approved", external.calledWith)
	}
}

func TestANotConnectedRefusalReachesTheModelWithTheToolThatClearsIt(t *testing.T) {
	external := &recordCatalogStandIn{
		discovered: []capability.ToolDescriptor{anExternalDescriptor("calendar__list_events")},
		answered: mcp.ToolResult{
			IsError:           true,
			Content:           []json.RawMessage{json.RawMessage(`{"type":"text","text":"calendar is not connected for sample@example.test"}`)},
			StructuredContent: json.RawMessage(`{"code":"not_connected","server":"calendar","recovery":"connection_request"}`),
		},
	}
	toolCatalogBuilder, _ := aBuilderWith()
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestWithAnExternalCatalog(&recordCatalogStandIn{}, "calendar", external))

	result := invokeTool(t, toolSet, "calendar__list_events", `{"title":"내일"}`)

	if !result.Failed() {
		t.Fatalf("a refusal was read as a success: %+v", result)
	}
	if !strings.Contains(result.ContentText(), `"recovery":"connection_request"`) || !strings.Contains(result.ContentText(), `"code":"not_connected"`) {
		t.Fatalf("the model reads %q, without the refusal's code and recovery", result.ContentText())
	}
	if result.Failure.UserSafeSummary != "calendar is not connected for sample@example.test" || result.Failure.Stage != "external_tool" {
		t.Fatalf("the failure is %+v", result.Failure)
	}
	hints := result.Failure.RecoveryHints
	if len(hints) != 1 || !reflect.DeepEqual(hints[0].ToolNames, []string{"connection_request"}) || hints[0].Action != "not_connected" {
		t.Fatalf("the recovery reached the loop as %+v", hints)
	}
}
