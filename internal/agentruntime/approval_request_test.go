//go:build !nobundledharness

package agentruntime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate/holdrule"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func aReadDescriptor(name string) capability.ToolDescriptor {
	descriptor := aDescriptor(name, capability.AnsweredByRecord)
	descriptor.SideEffectClass = toolcontract.ToolSideEffectRead
	return descriptor
}

func aGatedDescriptor(name string) capability.ToolDescriptor {
	descriptor := aDescriptor(name, capability.AnsweredByRecord)
	descriptor.SideEffectClass = toolcontract.ToolSideEffectDestructive
	descriptor.RequiresApproval = true
	return descriptor
}

func aRecordTaskAdd() (*recordCatalogStandIn, *ToolCatalogBuilder) {
	standIn := &recordCatalogStandIn{
		discovered: []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)},
		answered:   mcp.ToolResult{StructuredContent: json.RawMessage(`{"tool":"task_add","result":{"taskID":"task-1"}}`)},
	}
	toolCatalogBuilder, _ := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord))
	return standIn, toolCatalogBuilder
}

func TestOnlyAWriteThatRunsUnaskedOffersToAskFirst(t *testing.T) {
	toolCatalogBuilder, _ := aBuilderWith(aDescriptor("task_add", capability.AnsweredByRecord), aReadDescriptor("task_list"), aGatedDescriptor("task_delete"))
	toolSet := toolCatalogBuilder.BuildToolSet(ToolCatalogRequest{})

	for name, isOffered := range map[string]bool{"task_add": true, "task_list": false, "task_delete": false} {
		definition, isFound := toolSet.ToolDefinition(name)
		if !isFound {
			t.Fatalf("%s is not registered", name)
		}
		if holdrule.AcceptsApprovalRequired(definition.InputSchema) != isOffered {
			t.Fatalf("%s offers to ask first: %v, expected %v, in %s", name, !isOffered, isOffered, definition.InputSchema)
		}
	}
}

func TestTheRequestToAskFirstNeverReachesTheRecord(t *testing.T) {
	standIn, toolCatalogBuilder := aRecordTaskAdd()
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestFrom(standIn, "sample@example.test"))

	result, errorValue := toolSet.InvokeInternal(context.Background(), toolcontract.ToolInvocation{
		ToolName: "task_add",
		Input:    json.RawMessage(`{"title":"쓰기","approvalRequired":true,"approvalReason":"물어보고 하라고 했다"}`),
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if result.Failed() || string(standIn.calledWith) != `{"title":"쓰기"}` {
		t.Fatalf("the record was called with %s, result %+v", standIn.calledWith, result.Failure)
	}
}

func TestAskingFirstWithoutAReasonIsRefusedBeforeTheRecord(t *testing.T) {
	standIn, toolCatalogBuilder := aRecordTaskAdd()
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestFrom(standIn, "sample@example.test"))

	result, errorValue := toolSet.InvokeInternal(context.Background(), toolcontract.ToolInvocation{
		ToolName: "task_add",
		Input:    json.RawMessage(`{"title":"쓰기","approvalRequired":true}`),
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if !result.Failed() || result.FailureCode() != toolcontract.FailureCodes.InvalidInput.String() {
		t.Fatalf("expected an invalid input refusal, got %+v", result)
	}
	if standIn.calledTool != "" {
		t.Fatalf("the record was called with %s", standIn.calledWith)
	}
}

func TestAnApprovedCallThatAskedFirstRunsWithoutTheRequest(t *testing.T) {
	standIn, toolCatalogBuilder := aRecordTaskAdd()
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	toolCatalogBuilder.UseTaskRunService(taskRunService)
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "물어보고 할 일 추가해")
	askedFirst := json.RawMessage(`{"title":"쓰기","approvalRequired":true,"approvalReason":"물어보고 하라고 했다"}`)
	hold := holdrecord.Open(taskRunService, taskRun.TaskRunID, agentcontract.HeldCall{ToolName: "task_add", ToolInput: askedFirst, ApprovedToolInput: askedFirst}, nil)
	toolSet := toolCatalogBuilder.BuildToolSet(aRequestFrom(standIn, "sample@example.test"))
	approvedContext := toolcontract.WithHoldID(toolcontract.WithTaskRunID(context.Background(), taskRun.TaskRunID), hold.ID)

	if _, errorValue := toolSet.InvokeInternal(approvedContext, toolcontract.ToolInvocation{ToolName: "task_add", Input: askedFirst}); errorValue != nil {
		t.Fatal(errorValue)
	}

	if string(standIn.calledWith) != `{"title":"쓰기"}` {
		t.Fatalf("the record was called with %s", standIn.calledWith)
	}
}
