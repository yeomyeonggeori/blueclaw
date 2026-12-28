//go:build js

package workerhost

import (
	"context"
	"io"
	"syscall/js"
)

type streamReader struct {
	reader js.Value
	unread []byte
}

func newStreamReader(stream js.Value) io.Reader {
	return &streamReader{reader: stream.Call("getReader")}
}

func (stream *streamReader) Read(buffer []byte) (int, error) {
	for len(stream.unread) == 0 {
		chunk, errorValue := await(context.Background(), stream.reader.Call("read"))
		if errorValue != nil {
			return 0, errorValue
		}
		if chunk.Get("done").Bool() {
			return 0, io.EOF
		}
		stream.unread = bytesOf(chunk.Get("value"))
	}
	count := copy(buffer, stream.unread)
	stream.unread = stream.unread[count:]
	return count, nil
}

func bytesOf(chunk js.Value) []byte {
	content := make([]byte, chunk.Get("byteLength").Int())
	js.CopyBytesToGo(content, chunk)
	return content
}

type streamWriter struct {
	writer js.Value
}

func newStreamWriter(stream js.Value) io.WriteCloser {
	return streamWriter{writer: stream.Call("getWriter")}
}

func (stream streamWriter) Write(content []byte) (int, error) {
	chunk := js.Global().Get("Uint8Array").New(len(content))
	js.CopyBytesToJS(chunk, content)
	if _, errorValue := await(context.Background(), stream.writer.Call("write", chunk)); errorValue != nil {
		return 0, errorValue
	}
	return len(content), nil
}

func (stream streamWriter) Close() error {
	_, errorValue := await(context.Background(), stream.writer.Call("close"))
	return errorValue
}
