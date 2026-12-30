package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/llmexchange"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/runsharing"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	privateWords = "the salary table"
	asAlice      = "viewerEmail=alice@example.com"
	asBobAdmin   = "viewerEmail=bob@example.com&viewerIsAdmin=true"
	asCarolAdmin = "viewerEmail=carol@example.com&viewerIsAdmin=true"
	asStranger   = "viewerEmail=stranger@example.com&viewerIsAdmin=true"
	asTheHost    = ""
)

type privateRun struct {
	t       *testing.T
	handler TaskMonitorHandler
	run     task.TaskRun
}

func newPrivateRun(t *testing.T) privateRun {
	t.Helper()
	events := task.NewTaskEventService()
	runs := task.NewTaskRunService(events)
	steps := task.NewTaskStepService()
	identityService := identity.NewIdentityService(policy.PolicyProjection{
		PersonIDByEmail:       map[string]string{"alice@example.com": "person-1", "bob@example.com": "person-2", "carol@example.com": "person-3"},
		DisplayNameByPersonID: map[string]string{"person-1": "Alice", "person-2": "Bob", "person-3": "Carol"},
	})
	run := runs.CreateTaskRun("person-1", "conversation-1", privateWords)
	runs.AppendTaskEvent(run.TaskRunID, "tool.calendar__list_events.requested", `{"observationID":"call-1","toolName":"calendar__list_events","input":{"query":"`+privateWords+`"}}`)
	runs.AppendTaskEvent(run.TaskRunID, "tool.calendar__list_events.result", `{"observationID":"call-1","summary":"`+privateWords+`","effects":[{"path":"artifacts/`+privateWords+`.docx"}]}`)
	runs.AppendTaskEvent(run.TaskRunID, agentcontract.TaskEventLLMCall, `{"kind":"chat","costUSD":0.25,"error":"`+privateWords+`"}`)
	runs.AppendTaskEvent(run.TaskRunID, agentcontract.TaskEventConnectorReplySent, `{"message":"`+privateWords+`"}`)
	if _, errorValue := runs.FailTaskRun(run.TaskRunID, privateWords); errorValue != nil {
		t.Fatal(errorValue)
	}
	return privateRun{t: t, run: run, handler: TaskMonitorHandler{TaskRunService: runs, TaskStepService: steps, TaskEventService: events, IdentityService: identityService, RunSharing: runsharing.Desk{Runs: runs, Messenger: reachableRequester{}}}}
}

type reachableRequester struct{ refusal error }

func (requester reachableRequester) AskToShare(context.Context, runsharing.Question) (runsharing.PostedQuestion, error) {
	return runsharing.PostedQuestion{MessageID: "message-1"}, requester.refusal
}

func (reachableRequester) CloseQuestion(context.Context, runsharing.Question, runsharing.PostedQuestion, runsharing.State) {
}

func (reachableRequester) TellReader(context.Context, runsharing.Question, runsharing.State) {}

func TestARequestThatReachesNobodySaysSoAndIsNotRecorded(t *testing.T) {
	private := newPrivateRun(t)
	private.handler.RunSharing.Messenger = reachableRequester{refusal: errors.New("nowhere to ask them")}

	if code, _ := private.post(private.handler.HandleRequestRunContent, `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true}`); code != http.StatusServiceUnavailable {
		t.Fatalf("a request nobody received answered %d", code)
	}
	private.expectStanding(asBobAdmin, false, true)
}

func (private privateRun) get(handle http.HandlerFunc, query string) (int, string) {
	response := httptest.NewRecorder()
	handle(response, httptest.NewRequest(http.MethodGet, "/admin/api/run?"+strings.ReplaceAll(query, " ", "%20"), nil))
	return response.Code, response.Body.String()
}

func (private privateRun) post(handle http.HandlerFunc, body string) (int, runContentResponse) {
	response := httptest.NewRecorder()
	handle(response, httptest.NewRequest(http.MethodPost, "/admin/api/run/content", strings.NewReader(strings.ReplaceAll(body, "RUN", private.run.TaskRunID))))
	var answer runContentResponse
	_ = json.Unmarshal(response.Body.Bytes(), &answer)
	return response.Code, answer
}

func (private privateRun) detail(viewer string) (int, string) {
	return private.get(private.handler.HandleGetTaskRun, "taskRunID="+private.run.TaskRunID+"&"+viewer)
}

func (private privateRun) expectReads(viewer string, isReadable bool) {
	private.t.Helper()
	_, detail := private.detail(viewer)
	_, list := private.get(private.handler.HandleListTaskRun, viewer)
	for name, document := range map[string]string{"detail": detail, "list": list} {
		if strings.Contains(document, privateWords) != isReadable {
			private.t.Errorf("%s of %q says the private words: %v, want %v\n%s", name, viewer, !isReadable, isReadable, document)
		}
		if strings.Contains(document, `"isContentWithheld":true`) == isReadable {
			private.t.Errorf("%s of %q does not say truthfully whether something is withheld", name, viewer)
		}
	}
}

func TestAnAdministratorSeesThatARunHappenedAndNotWhatItSaid(t *testing.T) {
	private := newPrivateRun(t)

	private.expectReads(asAlice, true)
	private.expectReads(asTheHost, true)
	private.expectReads(asBobAdmin, false)
	private.expectReads(asStranger, false)
	private.expectReads("viewerIsAdmin=true", false)

	_, detail := private.detail(asBobAdmin)
	for _, fact := range []string{"Alice", "failed", "tool.calendar__list_events.requested", "tool.calendar__list_events.result", "0.25"} {
		if !strings.Contains(detail, fact) {
			t.Errorf("the summary lost %s: %s", fact, detail)
		}
	}
	if code, _ := private.detail("viewerEmail=bob@example.com"); code != http.StatusNotFound {
		t.Fatalf("a colleague who is no administrator got %d", code)
	}
}

func TestARunIsReadByTheOneItWasSharedWithUntilThatIsTakenBack(t *testing.T) {
	private := newPrivateRun(t)
	ask := `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true}`
	answer := func(isShared string) string {
		return `{"taskRunID":"RUN","viewerEmail":"alice@example.com","readerPersonID":"person-2","isShared":` + isShared + `}`
	}

	code, asked := private.post(private.handler.HandleRequestRunContent, ask)
	if code != http.StatusOK || asked != (runContentResponse{TaskRunID: private.run.TaskRunID, State: runsharing.StateRequested, IsChanged: true, RequesterEmail: asked.RequesterEmail, ReaderEmail: asked.ReaderEmail}) {
		t.Fatalf("asking answered %d %+v", code, asked)
	}
	private.expectReads(asBobAdmin, false)
	if _, again := private.post(private.handler.HandleRequestRunContent, ask); again.IsChanged || again.State != runsharing.StateRequested {
		t.Fatalf("asking twice counted as two requests: %+v", again)
	}
	if _, detail := private.detail(asAlice); !strings.Contains(detail, `"contentReaders":[{"personID":"person-2","displayName":"Bob","state":"requested"`) {
		t.Fatalf("the requester does not see who asked: %s", detail)
	}
	if _, detail := private.detail(asCarolAdmin); !strings.Contains(detail, `"contentReaders":[]`) {
		t.Fatalf("another administrator sees who asked: %s", detail)
	}

	private.post(private.handler.HandleAnswerRunContent, answer("true"))
	private.expectReads(asBobAdmin, true)
	private.expectReads(asCarolAdmin, false)

	private.post(private.handler.HandleAnswerRunContent, answer("false"))
	private.expectReads(asBobAdmin, false)
}

func (private privateRun) expectStanding(viewer string, isOwn bool, canAsk bool) {
	private.t.Helper()
	_, detail := private.detail(viewer)
	var said struct {
		IsViewersOwn     bool `json:"isViewersOwn"`
		CanAskForContent bool `json:"canAskForContent"`
	}
	if errorValue := json.Unmarshal([]byte(detail), &said); errorValue != nil {
		private.t.Fatal(errorValue)
	}
	if said.IsViewersOwn != isOwn || said.CanAskForContent != canAsk {
		private.t.Errorf("%q is told %+v, want own %v and able to ask %v", viewer, said, isOwn, canAsk)
	}
}

func TestADetailSaysWhoseRunItIsAndWhetherItCanBeAskedFor(t *testing.T) {
	private := newPrivateRun(t)
	private.expectStanding(asAlice, true, false)
	private.expectStanding(asAlice+"&viewerIsAdmin=true", true, false)
	private.expectStanding(asStranger, false, false)
	private.expectStanding(asTheHost, false, false)

	private.expectStanding(asBobAdmin, false, true)
	private.post(private.handler.HandleRequestRunContent, `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true}`)
	private.expectStanding(asBobAdmin, false, false)
	private.expectStanding(asCarolAdmin, false, true)

	private.post(private.handler.HandleAnswerRunContent, `{"taskRunID":"RUN","viewerEmail":"alice@example.com","readerPersonID":"person-2","isShared":false}`)
	private.expectStanding(asBobAdmin, false, true)

	private.handler.TaskRunService.AppendTaskEvent(private.run.TaskRunID, task.TaskEventRunContentExpired, "{}")
	private.expectStanding(asBobAdmin, false, false)
}

func TestOnlyTheRequesterSharesARunAndOnlyWithSomebodyWhoAsked(t *testing.T) {
	private := newPrivateRun(t)
	private.post(private.handler.HandleRequestRunContent, `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true}`)
	for name, body := range map[string]string{
		"the administrator answers for the requester": `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true,"readerPersonID":"person-2","isShared":true}`,
		"nobody is named as answering":                `{"taskRunID":"RUN","viewerIsAdmin":true,"readerPersonID":"person-2","isShared":true}`,
		"the reader never asked":                      `{"taskRunID":"RUN","viewerEmail":"alice@example.com","readerPersonID":"person-3","isShared":true}`,
		"the answer is missing":                       `{"taskRunID":"RUN","viewerEmail":"alice@example.com","readerPersonID":"person-2"}`,
	} {
		if code, _ := private.post(private.handler.HandleAnswerRunContent, body); code < 400 {
			t.Errorf("%s: answered %d", name, code)
		}
	}
	private.expectReads(asBobAdmin, false)
	private.expectReads(asCarolAdmin, false)
}

func TestNobodyAsksForWhatTheyCannotBeGiven(t *testing.T) {
	private := newPrivateRun(t)
	for name, body := range map[string]string{
		"a colleague who is no administrator": `{"taskRunID":"RUN","viewerEmail":"bob@example.com"}`,
		"the requester":                       `{"taskRunID":"RUN","viewerEmail":"alice@example.com","viewerIsAdmin":true}`,
		"somebody the company does not know":  `{"taskRunID":"RUN","viewerEmail":"stranger@example.com","viewerIsAdmin":true}`,
	} {
		if code, _ := private.post(private.handler.HandleRequestRunContent, body); code < 400 {
			t.Errorf("%s: answered %d", name, code)
		}
	}
	private.handler.TaskRunService.AppendTaskEvent(private.run.TaskRunID, task.TaskEventRunContentExpired, "{}")
	if code, _ := private.post(private.handler.HandleRequestRunContent, `{"taskRunID":"RUN","viewerEmail":"bob@example.com","viewerIsAdmin":true}`); code != http.StatusConflict {
		t.Fatalf("asking for content that is gone answered %d", code)
	}
}

type recordedElsewhere struct{ taskRunID string }

func (recordedElsewhere) FindLLMCallExchange(string) (llmexchange.Exchange, bool, error) {
	return llmexchange.Exchange{Request: privateWords}, true, nil
}

func (recordedElsewhere) FindPartedTaskEventDocument(string) (string, bool, error) {
	return privateWords, true, nil
}

func (record recordedElsewhere) FindLLMCallTaskRunID(string) (string, error) {
	return record.taskRunID, nil
}

func (record recordedElsewhere) FindTaskEventTaskRunID(string) (string, error) {
	return record.taskRunID, nil
}

func TestAModelExchangeAndATurnInputFollowTheirRun(t *testing.T) {
	private := newPrivateRun(t)
	guard := RunContentGuard{TaskRunService: private.handler.TaskRunService, TaskEventService: private.handler.TaskEventService, IdentityService: private.handler.IdentityService}
	for runName, record := range map[string]recordedElsewhere{"the run": {private.run.TaskRunID}, "no run": {""}} {
		for handlerName, handle := range map[string]http.HandlerFunc{
			"exchange":   LLMCallExchangeHandler{Repository: record, Guard: guard}.HandleGet,
			"turn input": TurnInputHandler{Repository: record, Guard: guard}.HandleGet,
		} {
			for viewer, isAllowed := range map[string]bool{asTheHost: true, asAlice: record.taskRunID != "", asBobAdmin: false, asStranger: false} {
				code, body := private.get(handle, "id=record-1&"+viewer)
				if (code == http.StatusOK) != isAllowed || strings.Contains(body, privateWords) != isAllowed {
					t.Errorf("%s of %s for %q answered %d %s", handlerName, runName, viewer, code, body)
				}
			}
		}
	}
}

type accountsOfTheRoom struct{}

func (accountsOfTheRoom) UpsertPlatformAccount(identity.PlatformAccountIdentity) error { return nil }

func (accountsOfTheRoom) ListPlatformAccount() ([]identity.PlatformAccountIdentity, error) {
	return []identity.PlatformAccountIdentity{
		{Platform: "buzz", ExternalUserID: "alice-key", Email: "alice@example.com", PersonID: "person-1"},
		{Platform: "buzz", ExternalUserID: "bob-key", Email: "bob@example.com", PersonID: "person-2"},
	}, nil
}

func TestAReceivedMessageIsReadByItsSender(t *testing.T) {
	identityService := identity.NewIdentityService(policy.PolicyProjection{
		PersonIDByEmail: map[string]string{"alice@example.com": "person-1", "bob@example.com": "person-2"},
	})
	identityService.UsePlatformAccountRepository(accountsOfTheRoom{})
	repository := &testConnectorEventDiagnosticRepository{diagnostics: []connectors.EventDiagnostic{{
		RawEventID: "buzz:room:message-1", Platform: "buzz", ExternalMessageID: "message-1", ConnectorStatus: "failed", IngestedAt: time.Now(),
		SenderID: "alice-key", SenderName: "Alice", PromptPreview: privateWords, ConnectorError: privateWords, Decision: json.RawMessage(`{"decisionAnswers":{"why":"` + privateWords + `"}}`),
	}}}
	handler := ConnectorEventDiagnosticHandler{Repository: repository, IdentityService: identityService}
	private := privateRun{t: t}
	for viewer, isReadable := range map[string]bool{asTheHost: true, asAlice: true, asBobAdmin: false, asStranger: false} {
		_, body := private.get(handler.HandleList, viewer)
		if strings.Contains(body, privateWords) != isReadable || strings.Contains(body, "Alice") != isReadable || !strings.Contains(body, `"connectorStatus":"failed"`) {
			t.Errorf("%q reads %s", viewer, body)
		}
	}
}
