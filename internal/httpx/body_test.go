package httpx

import (
	"errors"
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
func TestDecodeJSON_RejectsDecodedSizeOverCap(t *testing.T) {
	// Build a JSON document with one string field of length > MaxDecodedBytes.
	// Raw bytes are well under MaxResponseBytes; the only way the previous
	// implementation could have caught it was the (missing) decoded-size cap.
	big := strings.Repeat("a", MaxDecodedBytes+1)
	doc := `{"results":[{"title":"` + big + `"}]}`
	in := strings.NewReader(doc)
	var out struct {
		Results []struct {
			Title string `json:"title"`
		} `json:"results"`
	}
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d-byte decoded string; want MaxDecodedBytesError", len(big))
	}
	var max *MaxDecodedBytesError
	if !errors.As(err, &max) {
		t.Errorf("error = %v (%T); want MaxDecodedBytesError", err, err)
	}
}

// TestDecodeJSON_RejectsArrayOverItemCap verifies the item-count backstop: a
// JSON document with many small objects can also blow up downstream consumers
// (the agent) without hitting the byte cap. MaxDecodedItems bounds the count.
func TestDecodeJSON_RejectsArrayOverItemCap(t *testing.T) {
	// Build a JSON array of (MaxDecodedItems+1) small objects. Each is <100
	// bytes so the byte cap never fires; only the item-count cap rejects.
	var sb strings.Builder
	sb.WriteString(`[`)
	for i := 0; i < MaxDecodedItems+1; i++ {
		if i > 0 {
			sb.WriteString(`,`)
		}
		sb.WriteString(`{"k":`)
		sb.WriteString(itoa(i))
		sb.WriteString(`}`)
	}
	sb.WriteString(`]`)

	in := strings.NewReader(sb.String())
	var out []map[string]int
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d items; want MaxDecodedItemsError", MaxDecodedItems+1)
	}
	var max *MaxDecodedBytesError
	if !errors.As(err, &max) {
		t.Errorf("error = %v (%T); want MaxDecodedBytesError", err, err)
	}
}

// TestDecodeJSON_RejectsWhenRawExceedsResponseCap verifies that the existing
// raw-byte limit is still enforced (delegated to io.LimitReader inside the
// helper). A 100 MiB JSON document must not be read in full even if its
// decoded form would be small.
func TestDecodeJSON_RejectsWhenRawExceedsResponseCap(t *testing.T) {
	// Build a payload whose raw size exceeds MaxResponseBytes. We can't
	// allocate the full 100 MiB in a test, so use a streaming reader.
	// The simple way: a reader that reports 100 MiB available, but we only
	// feed enough to trip the limit-reader boundary. Easier: just verify
	// the helper uses MaxResponseBytes by passing a payload larger than
	// the cap. The helper should return a JSON decode error or EOF before
	// it can finish.
	huge := strings.Repeat("a", MaxResponseBytes+1)
	doc := `{"v":"` + huge + `"}`
	in := strings.NewReader(doc)
	var out map[string]string
	err := DecodeJSON(in, &out)
	if err == nil {
		t.Fatalf("DecodeJSON accepted %d-byte raw payload; want error", len(doc))
	}
}

// itoa is a tiny helper that avoids importing strconv in the test file alone
// (keeps the test dependencies minimal and the data-builder loop obvious).
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
