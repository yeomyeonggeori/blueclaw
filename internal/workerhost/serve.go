//go:build js

package workerhost

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"syscall/js"
)

func Serve(handler http.Handler) error {
	installed, errorValue := host()
	if errorValue != nil {
		return errorValue
	}
	installed.Call("serve", js.FuncOf(func(_ js.Value, arguments []js.Value) any {
		asked := arguments[0]
		return promiseOf(func(resolve func(js.Value)) error {
			return respond(handler, asked, resolve)
		})
	}))
	select {}
}

func promiseOf(work func(resolve func(js.Value)) error) js.Value {
	var executor js.Func
	executor = js.FuncOf(func(_ js.Value, settle []js.Value) any {
		resolve, reject := settle[0], settle[1]
		go func() {
			defer executor.Release()
			if errorValue := work(func(value js.Value) { resolve.Invoke(value) }); errorValue != nil {
				reject.Invoke(js.Global().Get("Error").New(errorValue.Error()))
			}
		}()
		return nil
	})
	return js.Global().Get("Promise").New(executor)
}

func respond(handler http.Handler, asked js.Value, resolve func(js.Value)) (errorValue error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, errorValue := requestOf(ctx, asked)
	if errorValue != nil {
		return errorValue
	}
	response := &streamedResponse{header: http.Header{}, resolve: resolve, giveUp: cancel}
	defer func() {
		if failure := recover(); failure != nil {
			slog.Error("workerhost.serve.panicked", "path", request.URL.Path, "failure", fmt.Sprint(failure))
			response.WriteHeader(http.StatusInternalServerError)
		}
		response.finish()
	}()
	handler.ServeHTTP(response, request)
	return nil
}

func requestOf(ctx context.Context, asked js.Value) (*http.Request, error) {
	var body io.Reader = http.NoBody
	if stream := asked.Get("body"); stream.Truthy() {
		body = newStreamReader(stream)
	}
	request, errorValue := http.NewRequestWithContext(ctx, asked.Get("method").String(), asked.Get("url").String(), body)
	if errorValue != nil {
		return nil, errorValue
	}
	keepHeader := js.FuncOf(func(_ js.Value, entry []js.Value) any {
		request.Header.Add(entry[1].String(), entry[0].String())
		return nil
	})
	defer keepHeader.Release()
	asked.Get("headers").Call("forEach", keepHeader)
	request.RequestURI = request.URL.RequestURI()
	request.RemoteAddr = "127.0.0.1:0"
	return request, nil
}

type streamedResponse struct {
	header    http.Header
	resolve   func(js.Value)
	giveUp    context.CancelFunc
	body      io.WriteCloser
	isStarted bool
}

func (response *streamedResponse) Header() http.Header {
	return response.header
}

func (response *streamedResponse) WriteHeader(status int) {
	if response.isStarted || status < http.StatusOK {
		return
	}
	response.isStarted = true
	readable := js.Null()
	if carriesBody(status) {
		stream := js.Global().Get("TransformStream").New()
		readable = stream.Get("readable")
		response.body = newStreamWriter(stream.Get("writable"))
	}
	response.resolve(js.Global().Get("Response").New(readable, map[string]any{"status": status, "headers": response.headerPairs()}))
}

func carriesBody(status int) bool {
	return status != http.StatusNoContent && status != http.StatusResetContent && status != http.StatusNotModified
}

func (response *streamedResponse) headerPairs() []any {
	pairs := []any{}
	for name, values := range response.header {
		for _, value := range values {
			pairs = append(pairs, []any{name, value})
		}
	}
	return pairs
}

func (response *streamedResponse) Write(content []byte) (int, error) {
	response.WriteHeader(http.StatusOK)
	if response.body == nil {
		return 0, http.ErrBodyNotAllowed
	}
	written, errorValue := response.body.Write(content)
	if errorValue != nil {
		response.giveUp()
	}
	return written, errorValue
}

func (response *streamedResponse) Flush() {
	response.WriteHeader(http.StatusOK)
}

func (response *streamedResponse) finish() {
	response.WriteHeader(http.StatusOK)
	if response.body != nil {
		_ = response.body.Close()
	}
}
