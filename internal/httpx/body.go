package httpx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// MaxResponseBytes caps how much of any API response body callers read,
// guarding against hostile or accidentally huge payloads.
const MaxResponseBytes = 10 << 20 // 10 MiB

// MaxDecodedBytes caps the total size of all string values decoded from a JSON
// response. MaxResponseBytes alone limits raw bytes read; a hostile provider
// can still ship up to MaxResponseBytes of *valid* JSON whose decoded form
// is far larger in memory (one record with a 10 MiB string is the trivial
// case). MaxDecodedBytes bounds the decoded-string total so the agent never
// allocates more than this from a single response.
const MaxDecodedBytes = 10 << 20 // 10 MiB

// MaxDecodedItems caps the number of tokens (delimiters + scalars) seen
// during a single JSON decode. The byte cap alone misses the case where the
// upstream returns many small items whose total downstream effect on the
// agent is large (a 100k-item result list still fits in 1 MiB of raw bytes).
const MaxDecodedItems = 10000

// MaxDecodedBytesError signals that decoding was aborted because the response
// exceeded either the decoded-byte or decoded-item cap. It maps to the same
// exit-code family as other runtime errors (exit 1) — calling agents can
// treat it like any other truncated-response failure.
type MaxDecodedBytesError struct {
	// Decoded bytes observed when the byte cap fired. Zero when the item cap
	// fired.
	Decoded int64
	// Items observed when the item cap fired. Zero when the byte cap fired.
	Items int
	// Cap is the limit that was exceeded, in the same unit as the matching
	// non-zero field above.
	Cap int64
}

func (e *MaxDecodedBytesError) Error() string {
	if e.Items > 0 {
		return fmt.Sprintf("response exceeds %d decoded items (saw %d)", e.Cap, e.Items)
	}
	return fmt.Sprintf("response exceeds %d decoded bytes (saw %d)", e.Cap, e.Decoded)
}

// DrainClose drains and closes a response body so the keep-alive connection can
// be reused, then closed. Safe to defer immediately after a successful Do.
func DrainClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, MaxResponseBytes))
	_ = body.Close()
}

// DecodeJSON decodes one JSON document from r into v, enforcing three caps:
//   - MaxResponseBytes on the raw bytes read off the wire (existing behavior).
//   - MaxDecodedBytes on the sum of string-token lengths in the document.
//   - MaxDecodedItems on the total number of JSON tokens (delimiters + scalars).
//
// A MaxDecodedBytesError is returned when either decoded cap fires. The raw
// response is buffered in memory; the buffer is bounded by MaxResponseBytes.
func DecodeJSON(r io.Reader, v any) error {
	// 1) Buffer the response, bounded by the raw-byte cap. Reading into a
	// bytes.Buffer first lets us enforce the decoded-size caps in a single
	// pass over the token stream and then decode the final value without
	// needing a seekable upstream reader.
	buf, err := io.ReadAll(io.LimitReader(r, MaxResponseBytes+1))
	if err != nil {
		return err
	}
	if int64(len(buf)) > MaxResponseBytes {
		return &MaxDecodedBytesError{Decoded: int64(len(buf)), Cap: int64(MaxResponseBytes)}
	}

	// 2) Token pass: enforce decoded-byte and decoded-item caps before
	// allocating the final value.
	tokDec := json.NewDecoder(bytes.NewReader(buf))
	var totalBytes int64
	var totalItems int
	for {
		_, err := tokDec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		totalItems++
		if totalItems > MaxDecodedItems {
			return &MaxDecodedBytesError{Items: totalItems, Cap: int64(MaxDecodedItems)}
		}
	}
	// Walk the token stream a second time to count string-token bytes: the
	// first pass already validated token count, so this is bounded.
	tokDec = json.NewDecoder(bytes.NewReader(buf))
	for {
		tok, err := tokDec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if s, ok := tok.(string); ok {
			totalBytes += int64(len(s))
			if totalBytes > MaxDecodedBytes {
				return &MaxDecodedBytesError{Decoded: totalBytes, Cap: int64(MaxDecodedBytes)}
			}
		}
	}

	// 3) Caps cleared; decode the final value from the buffered body.
	return json.Unmarshal(buf, v)
}
