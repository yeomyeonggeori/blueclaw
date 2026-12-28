//go:build js

package workerhost

import (
	"errors"
	"syscall/js"
)

const GlobalName = "blueclawWorker"

var ErrNoHost = errors.New("this build runs inside a Worker that sets globalThis." + GlobalName + ", and nothing set it")

func host() (js.Value, error) {
	installed := js.Global().Get(GlobalName)
	if installed.IsUndefined() {
		return js.Undefined(), ErrNoHost
	}
	return installed, nil
}
