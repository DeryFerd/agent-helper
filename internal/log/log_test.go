package log

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestNotice_QuietIsHumanOneLine verifies the default (non-verbose) path: the
// rendered output is a single human-readable line, not a JSON record, and
// contains the user's message text. This is the contract every existing
// caller relies on today; the verbose path is purely additive.
func TestNotice_QuietIsHumanOneLine(t *testing.T) {
	var buf bytes.Buffer
	n := New(false, &buf)
	n("search exa unavailable; falling back to brave")
	got := buf.String()
	if strings.Count(got, "\n") != 1 {
		t.Errorf("quiet notice = %q; want exactly one trailing newline", got)
	}
	if !strings.Contains(got, "search exa unavailable; falling back to brave") {
		t.Errorf("quiet notice = %q; want to contain the message", got)
	}
	// A JSON record would start with '{'. The quiet path must not.
	if strings.HasPrefix(strings.TrimSpace(got), "{") {
		t.Errorf("quiet notice = %q; must not be JSON", got)
	}
}

// TestNotice_VerboseIsJSONRecord verifies the verbose path: every call
// produces a parseable JSON object with the expected fields, written as one
// line per call. This is the contract an agent can grep / pipe into jq.
func TestNotice_VerboseIsJSONRecord(t *testing.T) {
	var buf bytes.Buffer
	n := New(true, &buf)
	n("search exa unavailable; falling back to brave")

	got := buf.String()
	if strings.Count(got, "\n") != 1 {
		t.Errorf("verbose notice = %q; want exactly one trailing newline", got)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(got)), &rec); err != nil {
		t.Fatalf("verbose notice is not valid JSON: %v\n%s", err, got)
	}
	if rec["msg"] != "search exa unavailable; falling back to brave" {
		t.Errorf("msg = %v, want the original string", rec["msg"])
	}
	if rec["level"] != "notice" {
		t.Errorf("level = %v, want \"notice\"", rec["level"])
	}
	// ts is set, and is a non-zero RFC3339 timestamp.
	ts, ok := rec["ts"].(string)
	if !ok || ts == "" {
		t.Errorf("ts = %v (type %T); want a non-empty string", rec["ts"], rec["ts"])
	}
}

// TestNotice_VerboseMultipleCallsEachGetOwnLine verifies the verbose path
// emits one line per call (so a downstream `jq` stream sees one record per
// event), and that all records parse independently.
func TestNotice_VerboseMultipleCallsEachGetOwnLine(t *testing.T) {
	var buf bytes.Buffer
	n := New(true, &buf)
	n("first")
	n("second")
	n("third")

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3\n%s", len(lines), buf.String())
	}
	want := []string{"first", "second", "third"}
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d not valid JSON: %v\n%s", i, err, line)
		}
		if rec["msg"] != want[i] {
			t.Errorf("line %d msg = %v, want %q", i, rec["msg"], want[i])
		}
	}
}

// TestNotice_NilWriterIsSafe verifies the helper never panics on a nil
// writer; it should silently drop the record. This protects callers that
// pass nil in tests.
func TestNotice_NilWriterIsSafe(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("nil writer panicked: %v", r)
		}
	}()
	n := New(true, nil)
	n("should not panic")
	n("still fine")
}
