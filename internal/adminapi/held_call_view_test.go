package adminapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const heldQuestion = "Delete the weekly report?"

func holdADeletion(t *testing.T, private privateRun) holdrecord.Hold {
	t.Helper()
	runs := private.handler.TaskRunService
	waiting := runs.CreateTaskRun("person-1", "conversation-1", privateWords)
	hold := holdrecord.Open(runs, waiting.TaskRunID, agentcontract.HeldCall{ToolName: "task_delete", ToolInput: json.RawMessage(`{"taskHint":"weekly report"}`), Confirmation: heldQuestion}, nil)
	runs.AppendTaskEvent(waiting.TaskRunID, agentcontract.TaskEventConfirmationRequested, `{"holdID":"`+hold.ID+`","reasonCode":"destructive"}`)
	if _, errorValue := runs.PauseTaskRun(waiting.TaskRunID, task.TaskStatusWaitingApproval, heldQuestion); errorValue != nil {
		t.Fatal(errorValue)
	}
	return hold
}

func TestAWaitingRunSaysWhichCallItHolds(t *testing.T) {
	private := newPrivateRun(t)
	hold := holdADeletion(t, private)

	_, list := private.get(private.handler.HandleListTaskRun, "status=waiting_approval&"+asAlice)

	var listed []taskRunListItem
	if errorValue := json.Unmarshal([]byte(list), &listed); errorValue != nil || len(listed) != 1 || listed[0].HeldCall == nil {
		t.Fatalf("the waiting run answered %s (%v)", list, errorValue)
	}
	held := *listed[0].HeldCall
	if held.HoldID != hold.ID || held.ToolName != "task_delete" || held.SideEffectClass != "destructive" || held.Question != heldQuestion || string(held.Input) != `{"taskHint":"weekly report"}` || held.OffersChoices {
		t.Fatalf("the held call reads as %+v", held)
	}
}

func TestAnAdministratorIsNotToldWhatAColleaguesRunWaitsToDo(t *testing.T) {
	private := newPrivateRun(t)
	holdADeletion(t, private)

	_, list := private.get(private.handler.HandleListTaskRun, "status=waiting_approval&"+asBobAdmin)

	if !strings.Contains(list, "waiting_approval") || strings.Contains(list, "heldCall") || strings.Contains(list, heldQuestion) {
		t.Fatalf("an administrator reads %s", list)
	}
}

func TestARunListIsReadToItsEndAPageAtATime(t *testing.T) {
	private := newPrivateRun(t)
	for range 4 {
		private.handler.TaskRunService.CreateTaskRun("person-1", "conversation-1", "another request")
	}

	seen := map[string]bool{}
	cursor := ""
	for range 3 {
		var page struct {
			TaskRuns   []taskRunListItem `json:"taskRuns"`
			TotalCount int               `json:"totalCount"`
			NextCursor string            `json:"nextCursor"`
		}
		_, document := private.get(private.handler.HandleListTaskRun, "includeTotal=true&limit=2&cursor="+cursor+"&"+asAlice)
		if errorValue := json.Unmarshal([]byte(document), &page); errorValue != nil || page.TotalCount != 5 {
			t.Fatalf("a page answered %s (%v)", document, errorValue)
		}
		for _, taskRun := range page.TaskRuns {
			seen[taskRun.TaskRunID] = true
		}
		cursor = page.NextCursor
	}
	if len(seen) != 5 || cursor != "" {
		t.Fatalf("three pages of two showed %d of 5 runs and ended on cursor %q", len(seen), cursor)
	}
	if code, _ := private.get(private.handler.HandleListTaskRun, "includeTotal=true&cursor=invented&"+asAlice); code != http.StatusBadRequest {
		t.Fatalf("an invented cursor answered %d", code)
	}
}
