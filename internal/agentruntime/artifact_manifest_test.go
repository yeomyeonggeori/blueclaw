package agentruntime

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/runsummary"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
)

func TestArtifactManifestBoundsNewestFirstAndFiltersConversation(t *testing.T) {
	workspaceRootPath := t.TempDir()
	workspaceDefaultPath := filepath.Join(workspaceRootPath, "private", "people", "person-1")
	taskRunService := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskArtifactService := taskstate.NewTaskArtifactService()
	baseModifiedAt := time.Date(2026, time.June, 12, 1, 0, 0, 0, time.UTC)

	for index := 0; index < 12; index++ {
		artifactPath := createManifestTestArtifact(t, workspaceDefaultPath, "deck-"+twoDigitString(index), baseModifiedAt.Add(time.Duration(index)*time.Minute))
		taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "make deck")
		taskRunService.AppendTaskEvent(taskRun.TaskRunID, "tool.file_promote.result", `{"path":"artifacts/deck-`+twoDigitString(index)+`/`+filepath.Base(artifactPath)+`"}`)
	}

	createManifestTestArtifact(t, workspaceDefaultPath, "other", baseModifiedAt.Add(24*time.Hour))
	otherTaskRun := taskRunService.CreateTaskRun("person-1", "conversation-2", "make other deck")
	taskRunService.AppendTaskEvent(otherTaskRun.TaskRunID, "tool.file_promote.result", `{"path":"artifacts/other/other.pptx"}`)

	manifest := buildConversationArtifactManifest(agentcontract.AgentTurnRequest{
		ConversationID:       "conversation-1",
		WorkspaceRootPath:    workspaceRootPath,
		WorkspaceDefaultPath: workspaceDefaultPath,
		ExistingTaskRunID:    "",
		ArtifactManifest:     nil,
		RequesterIdentity: agentcontract.RequesterIdentity{
			RequesterPersonID: "person-1",
		},
	}, taskRunService, taskArtifactService, &endedRunArtifactCandidates{})

	if len(manifest) != 10 {
		t.Fatalf("expected ten manifest entries, got %+v", manifest)
	}
	if !strings.Contains(manifest[0].RelativePath, "deck-11") {
		t.Fatalf("expected newest artifact first, got %+v", manifest)
	}
	if !strings.Contains(manifest[9].RelativePath, "deck-02") {
		t.Fatalf("expected bounded newest entries through deck-02, got %+v", manifest)
	}
	for _, entry := range manifest {
		if strings.Contains(entry.RelativePath, "other") || strings.Contains(entry.RelativePath, "deck-00") || strings.Contains(entry.RelativePath, "deck-01") {
			t.Fatalf("expected conversation-filtered newest entries, got %+v", manifest)
		}
	}
}

func TestArtifactManifestIncludesTaskArtifactLedgerPath(t *testing.T) {
	workspaceRootPath := t.TempDir()
	workspaceDefaultPath := filepath.Join(workspaceRootPath, "private", "people", "person-1")
	taskRunService := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskArtifactService := taskstate.NewTaskArtifactService()
	modifiedAt := time.Date(2026, time.June, 12, 2, 0, 0, 0, time.UTC)
	createManifestTestArtifact(t, workspaceDefaultPath, "ledger", modifiedAt)
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "make deck")
	taskArtifactService.AddTaskArtifactBody(taskRun.TaskRunID, "tool.file_promote.result", `{"path":"artifacts/ledger/ledger.pptx"}`)

	manifest := buildConversationArtifactManifest(agentcontract.AgentTurnRequest{
		ConversationID:       "conversation-1",
		WorkspaceRootPath:    workspaceRootPath,
		WorkspaceDefaultPath: workspaceDefaultPath,
	}, taskRunService, taskArtifactService, &endedRunArtifactCandidates{})

	if len(manifest) != 1 {
		t.Fatalf("expected one ledger manifest entry, got %+v", manifest)
	}
	if manifest[0].ProducingTool != "file_promote" || !strings.Contains(manifest[0].RelativePath, "ledger.pptx") {
		t.Fatalf("expected ledger artifact path and producing tool, got %+v", manifest)
	}
}

func TestArtifactManifestFindsTheSameFileOnceARunIsReducedToItsSummary(t *testing.T) {
	workspaceRootPath := t.TempDir()
	workspaceDefaultPath := filepath.Join(workspaceRootPath, "private", "people", "person-1")
	createManifestTestArtifact(t, workspaceDefaultPath, "ledger", time.Date(2026, time.June, 12, 2, 0, 0, 0, time.UTC))
	recorded := []agentcontract.TaskEvent{
		{Name: agentcontract.TaskEventAgentInstructionsLoaded, Body: `{"skillDecisions":[{"name":"office","status":"selected","reason":"a deck was asked for"}]}`},
		{Name: "tool.file_promote.result", Body: `{"summary":"saved the deck","effects":[{"objectType":"file","effect":"created","path":"artifacts/ledger/ledger.pptx"}]}`},
	}
	manifestOf := func(events []agentcontract.TaskEvent) []agentcontract.ArtifactManifestEntry {
		taskRunService := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
		taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "make deck")
		for _, event := range events {
			taskRunService.AppendTaskEvent(taskRun.TaskRunID, event.Name, event.Body)
		}
		manifest := buildConversationArtifactManifest(agentcontract.AgentTurnRequest{
			ConversationID:       "conversation-1",
			WorkspaceRootPath:    workspaceRootPath,
			WorkspaceDefaultPath: workspaceDefaultPath,
		}, taskRunService, taskstate.NewTaskArtifactService(), &endedRunArtifactCandidates{})
		for index := range manifest {
			manifest[index].TaskRunID = ""
		}
		return manifest
	}

	whole, summarized := manifestOf(recorded), manifestOf(runsummary.OfEvents(recorded))

	if len(whole) != 1 || whole[0].ProducingSkill != "office" || !reflect.DeepEqual(whole, summarized) {
		t.Fatalf("the whole record finds %+v and its summary finds %+v", whole, summarized)
	}
}

func createManifestTestArtifact(t *testing.T, workspaceDefaultPath string, artifactName string, modifiedAt time.Time) string {
	t.Helper()
	artifactDirectoryPath := filepath.Join(workspaceDefaultPath, "artifacts", artifactName)
	if errorValue := os.MkdirAll(artifactDirectoryPath, 0700); errorValue != nil {
		t.Fatalf("failed to create artifact directory: %v", errorValue)
	}
	artifactPath := filepath.Join(artifactDirectoryPath, artifactName+".pptx")
	if errorValue := os.WriteFile(artifactPath, []byte("pptx"), 0600); errorValue != nil {
		t.Fatalf("failed to write artifact: %v", errorValue)
	}
	if errorValue := os.Chtimes(artifactPath, modifiedAt, modifiedAt); errorValue != nil {
		t.Fatalf("failed to change artifact time: %v", errorValue)
	}
	return artifactPath
}

func twoDigitString(index int) string {
	if index < 10 {
		return "0" + strconv.Itoa(index)
	}
	return strconv.Itoa(index)
}

type taskRunStoreCountingEventReads struct {
	taskstate.TaskRunStore
	eventReadsByTaskRunID map[string]int
}

func (store *taskRunStoreCountingEventReads) ListTaskEvent(taskRunID string) []agentcontract.TaskEvent {
	store.eventReadsByTaskRunID[taskRunID]++
	return store.TaskRunStore.ListTaskEvent(taskRunID)
}

func TestArtifactManifestReadsAnEndedRunOnceAndARunningRunEveryTime(t *testing.T) {
	workspaceRootPath := t.TempDir()
	workspaceDefaultPath := filepath.Join(workspaceRootPath, "private", "people", "person-1")
	taskRunService := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	createManifestTestArtifact(t, workspaceDefaultPath, "ended", time.Date(2026, time.June, 12, 1, 0, 0, 0, time.UTC))
	createManifestTestArtifact(t, workspaceDefaultPath, "running", time.Date(2026, time.June, 12, 2, 0, 0, 0, time.UTC))
	endedRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "make the ended deck")
	taskRunService.AppendTaskEvent(endedRun.TaskRunID, "tool.file_promote.result", `{"path":"artifacts/ended/ended.pptx"}`)
	if _, errorValue := taskRunService.CompleteTaskRun(endedRun.TaskRunID, "made"); errorValue != nil {
		t.Fatal(errorValue)
	}
	runningRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "make the running deck")
	taskRunService.AppendTaskEvent(runningRun.TaskRunID, "tool.file_promote.result", `{"path":"artifacts/running/running.pptx"}`)
	store := &taskRunStoreCountingEventReads{TaskRunStore: taskRunService, eventReadsByTaskRunID: map[string]int{}}
	endedRuns := &endedRunArtifactCandidates{}
	request := agentcontract.AgentTurnRequest{
		ConversationID:       "conversation-1",
		WorkspaceRootPath:    workspaceRootPath,
		WorkspaceDefaultPath: workspaceDefaultPath,
		RequesterIdentity:    agentcontract.RequesterIdentity{RequesterPersonID: "person-1"},
	}

	first := buildConversationArtifactManifest(request, store, nil, endedRuns)
	second := buildConversationArtifactManifest(request, store, nil, endedRuns)

	if len(first) != 2 || !reflect.DeepEqual(first, second) {
		t.Fatalf("remembering an ended run changed the manifest: first %+v, second %+v", first, second)
	}
	if reads := store.eventReadsByTaskRunID[endedRun.TaskRunID]; reads != 1 {
		t.Fatalf("an ended run's events were read %d times, want once", reads)
	}
	if reads := store.eventReadsByTaskRunID[runningRun.TaskRunID]; reads != 2 {
		t.Fatalf("a running run's events were read %d times, want every time", reads)
	}
}
