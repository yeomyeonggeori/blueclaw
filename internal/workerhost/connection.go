//go:build js

package workerhost

import (
	"context"
	"io"
	"net"
	"syscall/js"
)

func Connect(ctx context.Context, address string) (net.Conn, error) {
	installed, errorValue := host()
	if errorValue != nil {
		return nil, errorValue
	}
	socket := installed.Call("connect", address)
	if _, errorValue := await(ctx, socket.Get("opened")); errorValue != nil {
		return nil, errorValue
	}
	near, far := net.Pipe()
	go receive(far, socket)
	go send(socket, far)
	return near, nil
}

func receive(far net.Conn, socket js.Value) {
	_, _ = io.Copy(far, newStreamReader(socket.Get("readable")))
	_ = far.Close()
}

func send(socket js.Value, far net.Conn) {
	_, _ = io.Copy(newStreamWriter(socket.Get("writable")), far)
	_, _ = await(context.Background(), socket.Call("close"))
}
