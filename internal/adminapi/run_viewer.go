package adminapi

import (
	"net/http"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
	"github.com/yeomyeonggeori/blueclaw/internal/runsummary"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

type runViewer struct {
	personID string
	isAdmin  bool
	isHost   bool
}

func viewerNamedBy(request *http.Request, identityService *identity.IdentityService) runViewer {
	query := request.URL.Query()
	return newRunViewer(query.Get("viewerEmail"), strings.EqualFold(strings.TrimSpace(query.Get("viewerIsAdmin")), "true"), identityService)
}

func newRunViewer(email string, isAdmin bool, identityService *identity.IdentityService) runViewer {
	email = strings.TrimSpace(email)
	viewer := runViewer{isAdmin: isAdmin, isHost: email == "" && !isAdmin}
	if email != "" && identityService != nil {
		viewer.personID, _ = identityService.ResolvePersonIDByEmail(email)
	}
	return viewer
}

func (viewer runViewer) isRequesterOf(taskRun task.TaskRun) bool {
	return viewer.personID != "" && viewer.personID == taskRun.RequesterPersonID
}

func (viewer runViewer) seesRun(taskRun task.TaskRun) bool {
	return viewer.isHost || viewer.isAdmin || viewer.isRequesterOf(taskRun)
}

func (viewer runViewer) readsContentOf(taskRun task.TaskRun, events []task.TaskEvent) bool {
	return viewer.isHost || viewer.isRequesterOf(taskRun) || viewer.isAdmin && runsharing.IsSharedWith(events, viewer.personID)
}

func (viewer runViewer) canAskFor(taskRun task.TaskRun, events []task.TaskEvent) bool {
	return viewer.isAdmin && viewer.personID != "" && !viewer.isRequesterOf(taskRun) && taskRun.RequesterPersonID != "" && !hasContentExpired(events)
}

func (viewer runViewer) isYetToAskFor(taskRun task.TaskRun, events []task.TaskEvent) bool {
	reader, isKnown := runsharing.ReaderOf(events, viewer.personID)
	return viewer.canAskFor(taskRun, events) && (!isKnown || reader.State == runsharing.StateDeclined)
}

func (viewer runViewer) eventsOf(taskRun task.TaskRun, events []task.TaskEvent) []task.TaskEvent {
	if viewer.readsContentOf(taskRun, events) {
		return events
	}
	return runsummary.ForAnotherPerson(events)
}

func (viewer runViewer) runOf(taskRun task.TaskRun, events []task.TaskEvent) (task.TaskRun, bool) {
	if viewer.readsContentOf(taskRun, events) {
		return taskRun, false
	}
	taskRun.Prompt, taskRun.Result, taskRun.FailureReason = "", "", ""
	return taskRun, true
}

func (viewer runViewer) readersOf(taskRun task.TaskRun, events []task.TaskEvent) []runsharing.Reader {
	if viewer.isHost || viewer.isRequesterOf(taskRun) {
		return runsharing.ReadersOf(events)
	}
	if reader, isKnown := runsharing.ReaderOf(events, viewer.personID); isKnown {
		return []runsharing.Reader{reader}
	}
	return []runsharing.Reader{}
}
