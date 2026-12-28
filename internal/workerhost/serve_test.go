//go:build js

package workerhost_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
	"github.com/yeomyeonggeori/blueclaw/internal/workerhost/workerhosttest"
)

func TestMain(m *testing.M) {
	workerhosttest.InstallNodeHost()
	routes := http.NewServeMux()
	routes.HandleFunc("POST /echo", func(response http.ResponseWriter, request *http.Request) {
		content, _ := io.ReadAll(request.Body)
		response.Header().Add("Seen", request.Header.Get("Said"))
		response.WriteHeader(http.StatusAccepted)
		fmt.Fprintf(response, "%s?%s %s", request.URL.Path, request.URL.RawQuery, content)
	})
	routes.HandleFunc("GET /nothing", func(response http.ResponseWriter, _ *http.Request) { response.WriteHeader(http.StatusNoContent) })
	routes.HandleFunc("GET /silent", func(http.ResponseWriter, *http.Request) {})
	routes.HandleFunc("GET /broken", func(http.ResponseWriter, *http.Request) { panic("a handler broke") })
	routes.HandleFunc("GET /events", func(response http.ResponseWriter, request *http.Request) {
		fmt.Fprint(response, "first")
		response.(http.Flusher).Flush()
		<-request.Context().Done()
	})
	go func() { panic(workerhost.Serve(routes)) }()
	time.Sleep(time.Millisecond)
	m.Run()
}

func settled(t *testing.T, promise js.Value) js.Value {
	t.Helper()
	answered := make(chan js.Value, 1)
	failed := make(chan string, 1)
	promise.Call("then",
		js.FuncOf(func(_ js.Value, arguments []js.Value) any { answered <- arguments[0]; return nil }),
		js.FuncOf(func(_ js.Value, arguments []js.Value) any {
			failed <- arguments[0].Call("toString").String()
			return nil
		}))
	select {
	case value := <-answered:
		return value
	case reason := <-failed:
		t.Fatal(reason)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon never answered")
	}
	return js.Undefined()
}

func ask(t *testing.T, address string, options map[string]any) js.Value {
	t.Helper()
	request := js.Global().Get("Request").New("http://daemon.internal"+address, options)
	return settled(t, js.Global().Get(workerhost.GlobalName).Call("ask", request))
}

func TestTheDaemonAnswersWhatTheWorkerAsks(t *testing.T) {
	answer := ask(t, "/echo?place=here", map[string]any{"method": "POST", "body": "안녕", "headers": map[string]any{"Said": "hello"}})
	if status := answer.Get("status").Int(); status != http.StatusAccepted {
		t.Errorf("status %d", status)
	}
	if seen := answer.Get("headers").Call("get", "seen").String(); seen != "hello" {
		t.Errorf("header %q", seen)
	}
	if body := settled(t, answer.Call("text")).String(); body != "/echo?place=here 안녕" {
		t.Errorf("body %q", body)
	}
}

func TestAnAnswerWithoutABodyStillArrives(t *testing.T) {
	for address, expected := range map[string]int{"/nothing": http.StatusNoContent, "/silent": http.StatusOK, "/broken": http.StatusInternalServerError, "/unknown": http.StatusNotFound} {
		if status := ask(t, address, map[string]any{}).Get("status").Int(); status != expected {
			t.Errorf("%s answered %d", address, status)
		}
	}
}

func TestAnAnswerArrivesWhileItIsStillWritten(t *testing.T) {
	reader := ask(t, "/events", map[string]any{}).Get("body").Call("getReader")
	chunk := settled(t, reader.Call("read"))
	text := js.Global().Get("TextDecoder").New().Call("decode", chunk.Get("value")).String()
	if !strings.HasPrefix(text, "first") {
		t.Fatalf("the first piece reads %q", text)
	}
}
