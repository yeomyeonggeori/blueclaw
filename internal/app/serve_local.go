//go:build !js

package app

import (
	"net"
	"net/http"
)

func serve(server *http.Server, whenListening func()) error {
	listener, errorValue := net.Listen("tcp", server.Addr)
	if errorValue != nil {
		return errorValue
	}
	whenListening()
	return server.Serve(listener)
}
