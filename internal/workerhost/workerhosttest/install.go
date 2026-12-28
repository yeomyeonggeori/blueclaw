//go:build js

package workerhosttest

import (
	_ "embed"
	"syscall/js"

	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
)

//go:embed host.js
var hostScript string

func InstallNodeHost() {
	installed := js.Global().Get("Function").New("require", hostScript).Invoke(js.Global().Get("require"))
	js.Global().Set(workerhost.GlobalName, installed)
}
