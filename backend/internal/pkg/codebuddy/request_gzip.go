package codebuddy

import (
	"bytes"
	"sync"

	"github.com/klauspost/compress/gzip"
)

// cnWorkGzipMinBytes is the size from which domestic WorkBuddy gzips a chat
// body; the CLI profiles and international WorkBuddy always do.
const cnWorkGzipMinBytes = 1024

// ChatRequestGzipped reports whether the official client for profile sends a
// chat body of n bytes gzip-encoded (codebuddy2api upstream_io
// _json_request_kwargs; the CLI's GzipRequestProcessor gzips every POST body
// to the product gateway when the product enables RequestBodyGzip).
func ChatRequestGzipped(profile string, n int) bool {
	switch profile {
	case ProfileCNWork:
		return n >= cnWorkGzipMinBytes
	case ProfileCNCLI, ProfileIntlCLI, ProfileIntlWork:
		return true
	}
	return false
}

// ChatTransferHeaders are the transfer headers of a chat request whose body
// EncodeChatRequestBody encoded with contentEncoding. The streamed reply is
// asked for uncompressed, as codebuddy2api does for chat: a compressed SSE
// stream would also hold each event back until the compressor flushed.
func ChatTransferHeaders(contentEncoding string) map[string]string {
	headers := map[string]string{"Accept-Encoding": "identity"}
	if contentEncoding != "" {
		headers["Content-Encoding"] = contentEncoding
	}
	return headers
}

var chatGzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression)
	return w
}}

// EncodeChatRequestBody returns the chat body as it goes on the wire for
// profile, and the Content-Encoding to send with it ("" for identity). An
// agent conversation's body is mostly replayed JSON history, which gzip cuts
// to a fraction: on a multi-megabyte turn that is most of the time the
// upload took before the upstream could start.
func EncodeChatRequestBody(body []byte, profile string) ([]byte, string) {
	if !ChatRequestGzipped(profile, len(body)) {
		return body, ""
	}
	var buf bytes.Buffer
	buf.Grow(len(body)/4 + 64)
	w, ok := chatGzipWriters.Get().(*gzip.Writer)
	if !ok || w == nil {
		w, _ = gzip.NewWriterLevel(nil, gzip.DefaultCompression)
	}
	w.Reset(&buf)
	_, writeErr := w.Write(body)
	closeErr := w.Close()
	chatGzipWriters.Put(w)
	if writeErr != nil || closeErr != nil {
		return body, ""
	}
	return buf.Bytes(), "gzip"
}
