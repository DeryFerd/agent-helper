package httpx

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// TestDecodeJSON_AllowsSmallPayload verifies the happy path: a small JSON
// document decodes cleanly and the value is populated.
func TestDecodeJSON_AllowsSmallPayload(t *testing.T) {
	in := strings.NewReader(`{"results":[{"title":"hi"}]}`)
	var out struct {
		Results []struct {
			Title string `json:"title"`
		} `json:"results"`
	}
	if err := DecodeJSON(in, &out); err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if len(out.Results) != 1 || out.Results[0].Title != "hi" {
		t.Errorf("decoded = %+v, want one result with title hi", out)
	}
}

// TestDecodeJSON_RejectsDecodedSizeOverCap is the regression test for S-1: a
// JSON document whose decoded *string* content exceeds MaxDecodedBytes must be
// rejected, even when the raw bytes fit under MaxResponseBytes. The cap is on
// decoded size so a hostile provider returning one huge valid JSON object
// cannot force the agent to allocate the full decoded form.
//
// To genuinely exercise the decoded-byte branch (not the raw-byte cap), the
// payload's raw size is asserted to be strictly under MaxResponseBytes while
// the single string field's decoded length exceeds MaxDecodedBytes.
func TestDecodeJSON_RejectsDecodedSizeOverCap(t *testing.T) {
	const fillLen = 6 << 20 // 6 MiB, comfortably between MaxDecodedBytes (5 MiB) and MaxResponseBytes (10 MiB)
	if fillLen <= MaxDecodedBytes {
		t.Fatalf("test invariant: fillLen=%d must exceed MaxDecodedBytes=%d", fillLen, MaxDecodedBytes)
	}
	if fillLen >= MaxResponseBytes {
		t.Fatalf("test invariant: fillLen=%d must be under MaxResponseBytes=%d", fillLen, MaxResponseBytes)
	}
	fill := strings.Repeat("a", fillLen)
	doc := `{"title":"` + fill + `"}`
	if int64(len(doc)) >= MaxResponseBytes {
		t.Fatalf("test invariant: raw doc size %d must be under MaxResponseBytes=%d", len(doc), MaxResponseBytes)
	}

	in := strings.NewReader(doc)
	var out struct {
		Title string `json:"title"`
	}
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d-byte decoded string; want MaxDecodedBytesError", fillLen)
	}
	var decErr *MaxDecodedBytesError
	if !errors.As(err, &decErr) {
		t.Errorf("error = %v (%T); want MaxDecodedBytesError", err, err)
	}
}

// TestDecodeJSON_RejectsArrayOverTokenCap verifies the token-count backstop:
// a JSON document with many small objects can also blow up downstream
// consumers (the agent) without hitting the byte cap. MaxDecodedTokens bounds
// the count. Each `{"k":<i>}` object contributes ~4 tokens (`, `{` `"k"` `:` `i` `}`)
// so the cap trips at ~MaxDecodedTokens/4 objects for this shape; we size the
// payload above that to force the cap.
func TestDecodeJSON_RejectsArrayOverTokenCap(t *testing.T) {
	const n = 50000 // comfortably above MaxDecodedTokens for the {"k":i} shape
	var sb strings.Builder
	sb.Grow(n * 12)
	sb.WriteString(`[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteString(`,`)
		}
		sb.WriteString(`{"k":`)
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString(`}`)
	}
	sb.WriteString(`]`)

	in := strings.NewReader(sb.String())
	var out []map[string]int
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d items; want MaxDecodedBytesError", n)
	}
	var decErr *MaxDecodedBytesError
	if !errors.As(err, &decErr) {
		t.Errorf("error = %v (%T); want MaxDecodedBytesError", err, err)
	}
}

// TestDecodeJSON_RejectsWhenRawExceedsResponseCap verifies that the existing
// raw-byte limit is still enforced. A raw payload over MaxResponseBytes is
// rejected as a transient error (the connection may have dropped mid-stream)
// via a separate MaxResponseBytesError so callers can retry it.
func TestDecodeJSON_RejectsWhenRawExceedsResponseCap(t *testing.T) {
	huge := strings.Repeat("a", MaxResponseBytes+1)
	doc := `{"v":"` + huge + `"}`
	in := strings.NewReader(doc)
	var out map[string]string
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d-byte raw payload; want error", len(doc))
	}
	var rawErr *MaxResponseBytesError
	if !errors.As(err, &rawErr) {
		t.Errorf("error = %v (%T); want MaxResponseBytesError", err, err)
	}
	// Raw overflow must NOT be a MaxDecodedBytesError: the decoded
	// caps are non-retriable, but raw overflow is.
	var decErr *MaxDecodedBytesError
	if errors.As(err, &decErr) {
		t.Errorf("raw overflow should not also satisfy MaxDecodedBytesError; got %v", err)
	}
}
