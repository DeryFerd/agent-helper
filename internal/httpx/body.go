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

// MaxDecodedBytes caps the total size of all string values decoded from a
// JSON response. MaxResponseBytes alone limits raw bytes read; a hostile
// provider can still ship up to MaxResponseBytes of *valid* JSON whose
// decoded form is far larger in memory (one record with a 10 MiB string
// would otherwise allocate the full string). MaxDecodedBytes bounds the
// decoded-string total, and is strictly less than MaxResponseBytes so the
// decoded cap can actually fire (a JSON string's decoded length is always
// <= its raw span, so total decoded bytes <= len(buf) <= MaxResponseBytes
// would make a cap equal to MaxResponseBytes unreachable).
const MaxDecodedBytes = 5 << 20 // 5 MiB

// MaxDecodedTokens caps the number of JSON tokens (delimiters + scalars)
// observed during a single decode. The byte cap alone misses the case
// where the upstream returns many small items whose total downstream
// effect on the agent is large (a 100k-item result list can fit in 1 MiB
// of raw bytes).
//
// Note: each `{"k":i}` object contributes ~4 tokens ( `{`, `"k"`, `:`, `i`,
// `}` ), so the cap trips at ~MaxDecodedTokens/4 such objects. A
// legitimate `exa_agent_run` output of ~1000 objects with 5 fields
// produces ~12,000 tokens, so 50,000 leaves headroom for structured
// results the agent actually wants to keep.
const MaxDecodedTokens = 50000

// MaxResponseBytesError signals that the raw response body exceeded
// MaxResponseBytes. It is a plain transient error: the connection may
// have dropped mid-stream, or the upstream may have misbehaved, but
// retrying is reasonable because the next attempt may succeed against
// the same provider.
type MaxResponseBytesError struct {
	Bytes int64
}

func (e *MaxResponseBytesError) Error() string {
	return fmt.Sprintf("response exceeds %d raw bytes (saw %d)", MaxResponseBytes, e.Bytes)
}

// MaxDecodedBytesError signals that decoding was aborted because the
// response exceeded a decoded cap (MaxDecodedBytes or MaxDecodedTokens).
// It is non-retriable: the upstream is hostile or broken in a way more
// requests will not fix.
type MaxDecodedBytesError struct {
	// Decoded bytes observed when the decoded-byte cap fired. Zero
	// when the token cap fired.
	Decoded int64
	// Tokens observed when the token cap fired. Zero when the
	// decoded-byte cap fired.
	Tokens int
	// Cap is the limit that was exceeded, in the same unit as the
	// matching non-zero field above.
	Cap int64
}

func (e *MaxDecodedBytesError) Error() string {
	if e.Tokens > 0 {
		return fmt.Sprintf("response exceeds %d decoded tokens (saw %d)", e.Cap, e.Tokens)
	}
	return fmt.Sprintf("response exceeds %d decoded bytes (saw %d)", e.Cap, e.Decoded)
}

// DrainClose drains and closes a response body so the keep-alive connection can
// be reused, then closed. Safe to defer immediately after a successful Do.
func DrainClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, MaxResponseBytes))
	_ = body.Close()
}

// ReadAll reads r to EOF, erroring with a MaxResponseBytesError when the body
// exceeds MaxResponseBytes. Unlike a bare io.LimitReader — which truncates
// silently, letting an oversize upstream response parse as complete data —
// overflow is detected and reported.
func ReadAll(r io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > MaxResponseBytes {
		return nil, &MaxResponseBytesError{Bytes: int64(len(buf))}
	}
	return buf, nil
}

// DecodeJSON decodes one JSON document from r into v, enforcing three caps:
//
//   - MaxResponseBytes on the raw bytes read off the wire.
//   - MaxDecodedBytes on the sum of string-token lengths in the document.
//   - MaxDecodedTokens on the total number of JSON tokens.
//
// A MaxDecodedBytesError is returned when any cap fires. The Raw field on
// that error tells the caller whether the raw-byte cap fired (a
// mid-stream truncation, usually transient) or a decoded cap fired (a
// hostile or broken upstream, non-transient).
//
// The response is buffered in memory; the buffer is bounded by
// MaxResponseBytes, so peak memory is O(MaxResponseBytes) regardless of
// how hostile the upstream is.
//
// Note: DecodeJSON uses json.Unmarshal for the final decode, which is
// stricter than json.Decoder.Decode about trailing data — non-whitespace
// bytes after the document produce an error. Single-doc providers don't
// send trailing data, but callers piping multiple documents should split
// before calling.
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
		// Raw overflow is a separate, transient error so callers
		// (agentrun) can retry it: the connection may have dropped
		// mid-stream.
		return &MaxResponseBytesError{Bytes: int64(len(buf))}
	}

	// Fast path: a body of N raw bytes yields at most N tokens (every token
	// spans at least one byte) and at most N decoded string bytes, so when
	// N <= MaxDecodedTokens (which is < MaxDecodedBytes) neither decoded cap
	// can fire and the token pass — a second full parse — is pure overhead.
	if len(buf) <= MaxDecodedTokens {
		return json.Unmarshal(buf, v)
	}

	// 2) Single token pass: enforce decoded-byte and token caps together.
	dec := json.NewDecoder(bytes.NewReader(buf))
	var totalBytes int64
	var totalTokens int
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		totalTokens++
		if totalTokens > MaxDecodedTokens {
			return &MaxDecodedBytesError{Tokens: totalTokens, Cap: int64(MaxDecodedTokens)}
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
