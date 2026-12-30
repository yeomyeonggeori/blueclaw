package adminapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

const runContentIsTheRequesters = "what this run read and wrote is for the person who asked for it, until they share it"

type runContentRequest struct {
	TaskRunID     string `json:"taskRunID"`
	ViewerEmail   string `json:"viewerEmail"`
	ViewerIsAdmin bool   `json:"viewerIsAdmin"`
}

type runContentAnswer struct {
	runContentRequest
	ReaderPersonID string `json:"readerPersonID"`
	IsShared       *bool  `json:"isShared"`
}

type runContentResponse struct {
	TaskRunID      string           `json:"taskRunID"`
	State          runsharing.State `json:"state"`
	IsChanged      bool             `json:"isChanged"`
	RequesterEmail string           `json:"requesterEmail"`
	ReaderEmail    string           `json:"readerEmail"`
}

func (taskMonitorHandler TaskMonitorHandler) HandleRequestRunContent(responseWriter http.ResponseWriter, request *http.Request) {
	var contentRequest runContentRequest
	if json.NewDecoder(request.Body).Decode(&contentRequest) != nil {
		http.Error(responseWriter, "invalid run content request", http.StatusBadRequest)
		return
	}
	viewer := newRunViewer(contentRequest.ViewerEmail, contentRequest.ViewerIsAdmin, taskMonitorHandler.IdentityService)
	taskRun, isFound := taskMonitorHandler.TaskRunService.FindTaskRun(strings.TrimSpace(contentRequest.TaskRunID))
	if !isFound || !viewer.isAdmin || viewer.personID == "" {
		http.Error(responseWriter, "task run not found", http.StatusNotFound)
		return
	}
	events := taskMonitorHandler.TaskEventService.ListTaskEvent(taskRun.TaskRunID)
	if viewer.isRequesterOf(taskRun) || taskRun.RequesterPersonID == "" || hasContentExpired(events) {
		http.Error(responseWriter, "there is nothing of this run to ask for", http.StatusConflict)
		return
	}
	reader, isKnown := runsharing.ReaderOf(events, viewer.personID)
	if isKnown && reader.State != runsharing.StateDeclined {
		writeJSON(responseWriter, http.StatusOK, taskMonitorHandler.contentResponse(taskRun, viewer.personID, reader.State, false))
		return
	}
	taskMonitorHandler.settleRunContent(responseWriter, taskRun, viewer.personID, task.TaskEventRunContentRequested, runsharing.RequestBody(viewer.personID), runsharing.StateRequested)
}

func (taskMonitorHandler TaskMonitorHandler) HandleAnswerRunContent(responseWriter http.ResponseWriter, request *http.Request) {
	var contentAnswer runContentAnswer
	if json.NewDecoder(request.Body).Decode(&contentAnswer) != nil || contentAnswer.IsShared == nil {
		http.Error(responseWriter, "invalid run content answer", http.StatusBadRequest)
		return
	}
	viewer := newRunViewer(contentAnswer.ViewerEmail, contentAnswer.ViewerIsAdmin, taskMonitorHandler.IdentityService)
	taskRun, isFound := taskMonitorHandler.TaskRunService.FindTaskRun(strings.TrimSpace(contentAnswer.TaskRunID))
	if !isFound || !viewer.isRequesterOf(taskRun) {
		http.Error(responseWriter, "task run not found", http.StatusNotFound)
		return
	}
	readerPersonID := strings.TrimSpace(contentAnswer.ReaderPersonID)
	reader, isAsking := runsharing.ReaderOf(taskMonitorHandler.TaskEventService.ListTaskEvent(taskRun.TaskRunID), readerPersonID)
	if !isAsking {
		http.Error(responseWriter, "nobody by that ID asked to read this run", http.StatusNotFound)
		return
	}
	state := runsharing.StateDeclined
	if *contentAnswer.IsShared {
		state = runsharing.StateShared
	}
	if reader.State == state {
		writeJSON(responseWriter, http.StatusOK, taskMonitorHandler.contentResponse(taskRun, readerPersonID, state, false))
		return
	}
	taskMonitorHandler.settleRunContent(responseWriter, taskRun, readerPersonID, task.TaskEventRunContentAnswered, runsharing.AnswerBody(readerPersonID, *contentAnswer.IsShared), state)
}

func (taskMonitorHandler TaskMonitorHandler) settleRunContent(responseWriter http.ResponseWriter, taskRun task.TaskRun, readerPersonID string, eventName string, body string, state runsharing.State) {
	if _, errorValue := taskMonitorHandler.TaskRunService.AppendTaskEventWithError(taskRun.TaskRunID, eventName, body); errorValue != nil {
		http.Error(responseWriter, "record who may read the run: "+errorValue.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(responseWriter, http.StatusOK, taskMonitorHandler.contentResponse(taskRun, readerPersonID, state, true))
}

func (taskMonitorHandler TaskMonitorHandler) contentResponse(taskRun task.TaskRun, readerPersonID string, state runsharing.State, isChanged bool) runContentResponse {
	return runContentResponse{
		TaskRunID:      taskRun.TaskRunID,
		State:          state,
		IsChanged:      isChanged,
		RequesterEmail: taskMonitorHandler.IdentityService.ResolvePersonPrimaryEmail(taskRun.RequesterPersonID),
		ReaderEmail:    taskMonitorHandler.IdentityService.ResolvePersonPrimaryEmail(readerPersonID),
	}
}

func (taskMonitorHandler TaskMonitorHandler) named(readers []runsharing.Reader) []runsharing.Reader {
	for index, reader := range readers {
		readers[index].DisplayName = taskMonitorHandler.resolveRequesterDisplayName(reader.PersonID)
	}
	return readers
}

func hasContentExpired(events []task.TaskEvent) bool {
	return slices.ContainsFunc(events, func(event task.TaskEvent) bool { return event.Name == task.TaskEventRunContentExpired })
}

type RunContentGuard struct {
	TaskRunService   *task.TaskRunService
	TaskEventService *task.TaskEventService
	IdentityService  *identity.IdentityService
}

func (guard RunContentGuard) allows(request *http.Request, findTaskRunID func() (string, error)) (bool, error) {
	viewer := viewerNamedBy(request, guard.IdentityService)
	if viewer.isHost {
		return true, nil
	}
	taskRunID, errorValue := findTaskRunID()
	if errorValue != nil || taskRunID == "" || guard.TaskRunService == nil || guard.TaskEventService == nil {
		return false, errorValue
	}
	taskRun, isFound := guard.TaskRunService.FindTaskRun(taskRunID)
	return isFound && viewer.readsContentOf(taskRun, guard.TaskEventService.ListTaskEvent(taskRunID)), nil
}

func refuseUnlessAllowed(responseWriter http.ResponseWriter, isAllowed bool, errorValue error) bool {
	if errorValue != nil {
		http.Error(responseWriter, errorValue.Error(), http.StatusInternalServerError)
		return true
	}
	if !isAllowed {
		http.Error(responseWriter, runContentIsTheRequesters, http.StatusForbidden)
		return true
	}
	return false
}
