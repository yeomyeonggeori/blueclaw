//go:build js

package workerhost

import (
	"context"
	"errors"
	"syscall/js"
)

type settlement struct {
	value      js.Value
	errorValue error
}

func await(ctx context.Context, promise js.Value) (js.Value, error) {
	settled := make(chan settlement, 1)
	var fulfilled, rejected js.Func
	release := func() {
		fulfilled.Release()
		rejected.Release()
	}
	fulfilled = js.FuncOf(func(_ js.Value, arguments []js.Value) any {
		release()
		settled <- settlement{value: firstOf(arguments)}
		return nil
	})
	rejected = js.FuncOf(func(_ js.Value, arguments []js.Value) any {
		release()
		settled <- settlement{errorValue: errors.New(wordsOf(firstOf(arguments)))}
		return nil
	})
	js.Global().Get("Promise").Call("resolve", promise).Call("then", fulfilled, rejected)
	select {
	case outcome := <-settled:
		return outcome.value, outcome.errorValue
	case <-ctx.Done():
		return js.Undefined(), ctx.Err()
	}
}

func firstOf(arguments []js.Value) js.Value {
	if len(arguments) == 0 {
		return js.Undefined()
	}
	return arguments[0]
}

func wordsOf(value js.Value) string {
	return js.Global().Get("String").Invoke(value).String()
}
