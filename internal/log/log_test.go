package log

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestNotice_QuietEmitsLevelAsPrefix verifies the default (non-verbose)
// path: the level string is the prefix on a single human-readable line,
// followed by a single space, the message text, and one trailing
// newline. The contract every existing caller relies on today;
// the verbose path is purely additive.
func TestNotice_QuietEmitsLevelAsPrefix(t *testing.T) {
	var buf bytes.Buffer
	n := New("notice", "web_search", false, &buf)
	n("exa unavailable; falling back to brave")

	got := buf.String()
	want := "notice: exa unavailable; falling back to brave\n"
	if got != want {
		t.Errorf("quiet notice = %q; want %q", got, want)
	}
}

// TestNotice_QuietLevelNoteIsStable verifies that an alternate level
// string (the transport module's "note:" prefix) is preserved end to
// end. The helper owns the formatting; callers pass the level.
func TestNotice_QuietLevelNoteIsStable(t *testing.T) {
	var buf bytes.Buffer
	n := New("note", "tallinn_transport", false, &buf)
	n("3 stops match; showing departures for the chosen one")

	got := buf.String()
	want := "note: 3 stops match; showing departures for the chosen one\n"
	if got != want {
		t.Errorf("quiet notice = %q; want %q", got, want)
	}
}

// TestNotice_VerboseIsJSONRecord verifies the verbose path: every call
// produces a parseable JSON object with the expected fields, written
// as one line per call. This is the contract an agent can grep or
// pipe into jq.
func TestNotice_VerboseIsJSONRecord(t *testing.T) {
	var buf bytes.Buffer
	n := New("notice", "web_search", true, &buf)
	n("exa unavailable; falling back to brave")

	got := buf.String()
	if strings.Count(got, "\n") != 1 {
		t.Errorf("verbose notice = %q; want exactly one trailing newline", got)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(got)), &rec); err != nil {
		t.Fatalf("verbose notice is not valid JSON: %v\n%s", err, got)
	}
	if rec["msg"] != "exa unavailable; falling back to brave" {
		t.Errorf("msg = %v, want the original string", rec["msg"])
	}
	if rec["level"] != "notice" {
		t.Errorf("level = %v, want \"notice\"", rec["level"])
	}
	if rec["module"] != "web_search" {
		t.Errorf("module = %v, want \"web_search\"", rec["module"])
	}
	// ts is set, and is a non-zero RFC3339 timestamp.
	ts, ok := rec["ts"].(string)
	if !ok || ts == "" {
		t.Errorf("ts = %v (type %T); want a non-empty string", rec["ts"], rec["ts"])
	}
}

// TestNotice_VerboseStripsTrailingNewline verifies the contract that
// callers pass bare messages and the verbose path does not echo a
// literal '\n' into the JSON msg field. A trailing newline in msg
// would defeat the clean-line-per-record contract for jq.
func TestNotice_VerboseStripsTrailingNewline(t *testing.T) {
	var buf bytes.Buffer
	n := New("notice", "exa_agent_run", true, &buf)
	// Callers historically passed "\n" because the helper used not to
	// add one. With the helper owning the format, the trailing newline
	// is stripped so the JSON msg field stays clean.
	n("transient error: retrying\n")

	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &rec); err != nil {
		t.Fatalf("verbose notice is not valid JSON: %v\n%s", err, buf.String())
	}
	if rec["msg"] != "transient error: retrying" {
		t.Errorf("msg = %v, want no trailing newline", rec["msg"])
	}
}

// TestNotice_VerboseMultipleCallsEachGetOwnLine verifies the verbose
// path emits one line per call (so a downstream `jq` stream sees one
// record per event), and that all records parse independently.
func TestNotice_VerboseMultipleCallsEachGetOwnLine(t *testing.T) {
	var buf bytes.Buffer
	n := New("notice", "web_search", true, &buf)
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
// writer; it should silently drop the record. This protects callers
// that pass nil in tests.
func TestNotice_NilWriterIsSafe(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("nil writer panicked: %v", r)
		}
	}()
	n := New("notice", "any", true, nil)
	n("should not panic")
	n("still fine")
}
