package httpx

import "io"

// MaxResponseBytes caps how much of any API response body callers read, guarding
// against hostile or accidentally huge payloads.
const MaxResponseBytes = 10 << 20 // 10 MiB

// DrainClose drains and closes a response body so the keep-alive connection can
// be reused, then closed. Safe to defer immediately after a successful Do.
func DrainClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, MaxResponseBytes))
	_ = body.Close()
}
