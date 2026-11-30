package agentruntime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/memory/memorytest"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract/harnesstest"
)

func TestTaskLauncherNamesTheRequesterBeforeTheRunCanEnd(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	harness := harnesstest.New(taskRunService)
	toolCatalogBuilder := NewToolCatalogBuilder()
	toolCatalogBuilder.UseMemoryStores(memorytest.Open(t), nil)

	requesterEmailsWhenTheRunEnded := []string{}
	taskRunService.RegisterTaskRunTransitionObserver(func(taskRun agentcontract.TaskRun) {
		if taskRun.Status != agentcontract.TaskStatusCompleted {
			return
		}
		requesterEmailsWhenTheRunEnded = append(requesterEmailsWhenTheRunEnded, extractionRequesterEmail(t, taskRunService.ListTaskEvent(taskRun.TaskRunID)))
	})

	_, errorValue := NewTaskLauncher(harness, taskRunService, toolCatalogBuilder).Launch(context.Background(), TaskLaunchRequest{
		Source:            TaskLaunchSourceConnector,
		SourceReference:   "mattermost:post-1",
		RequesterPersonID: "person-1",
		RequesterName:     "이샘플",
		RequesterEmail:    "sample@example.com",
		ProfileName:       "default",
		ConversationID:    "channel-1",
		Platform:          "mattermost",
		Prompt:            "Remember that the weekly review moved to Tuesday",
		PersonAccess:      policy.PersonAccess{PersonID: "person-1", Circles: []string{"member"}},
	})
	if errorValue != nil {
		t.Fatalf("expected launch to succeed: %v", errorValue)
	}
	if len(requesterEmailsWhenTheRunEnded) != 1 || requesterEmailsWhenTheRunEnded[0] != "sample@example.com" {
		t.Fatalf("expected the run to name its requester by the time it ended, since remembering it starts then, got %q", requesterEmailsWhenTheRunEnded)
	}
}

func extractionRequesterEmail(t *testing.T, events []agentcontract.TaskEvent) string {
	t.Helper()
	for _, event := range events {
		if event.Name != memory.ExtractionContextEventName {
			continue
		}
		var extractionContext memory.ExtractionContext
		if errorValue := json.Unmarshal([]byte(event.Body), &extractionContext); errorValue != nil {
			t.Fatalf("expected a readable extraction context, got %s", event.Body)
		}
		return extractionContext.RequesterEmail
	}
	return ""
}
