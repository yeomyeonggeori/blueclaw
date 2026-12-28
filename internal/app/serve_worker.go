//go:build js

package app

import (
	"net/http"

	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
)

func serve(server *http.Server, whenListening func()) error {
	whenListening()
	return workerhost.Serve(server.Handler)
}
