package search

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/httpx"
	"github.com/bepitulaz/agent-helper/internal/log"
)

// TestNoticeEndToEnd_QuietFallsBackByteIdentical is the integration test
// the original PR-3 was missing. It exercises a real orchestrator
// fallback through a fake Exa (500) and a fake Brave (200), captures
// the notice via the same log.New helper the production code path
// uses, and asserts the stderr output is the byte-exact string the
// pre-PR-3 codebase produced. This pins the "no double prefix, no
// double newline" contract for a real call site, not just for the
// bare-message convention log_test.go happens to use.
func TestNoticeEndToEnd_QuietFallsBackByteIdentical(t *testing.T) {
	exa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer exa.Close()
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"ok","url":"https://x","description":"d"}]}}`))
	}))
	defer brave.Close()

	var buf bytes.Buffer
	// This is exactly how internal/search/command.go wires the
	// Notice: a quiet, "notice"-level, "web_search"-module logger
	// pointed at a buffer (or, in production, at cmd.ErrOrStderr()).
	notice := log.New("notice", "web_search", false, &buf)

	orch, err := NewOrchestrator(Options{
		ExaKey:       "fake",
		BraveKey:     "fake",
		Provider:     "auto",
		Client:       httpx.New(),
		ExaBaseURL:   exa.URL,
		BraveBaseURL: brave.URL,
		Notice:       notice,
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.Search(context.Background(), Query{Terms: "context cancellation"}); err != nil {
		t.Fatalf("orch.Search: %v", err)
	}

	got := buf.String()
	// The exact byte sequence the pre-PR-3 codebase produced: the
	// orchestrator's call to notice produces "notice: " (level
	// prefix) + bare message + "\n" (helper-owned newline). The bare
	// message is what o.notice now passes (no embedded prefix,
	// no embedded trailing \n).
	want := "notice: exa unavailable (transient error); falling back to brave\n"
	if got != want {
		t.Errorf("quiet stderr = %q; want %q", got, want)
	}
	if strings.Count(got, "notice: notice:") > 0 {
		t.Errorf("quiet stderr has a double 'notice:' prefix: %q", got)
	}
	if strings.Count(got, "\n") != 1 {
		t.Errorf("quiet stderr = %q; want exactly one trailing newline", got)
	}
}

// TestNoticeEndToEnd_VerboseEmitsModuleAndLevel pins the verbose
// integration contract: the orchestrator's call to notice flows
// through log.New(verbose=true), and the resulting JSON record
// carries the module label, the level, and a clean msg field.
func TestNoticeEndToEnd_VerboseEmitsModuleAndLevel(t *testing.T) {
	exa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer exa.Close()
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"ok","url":"https://x","description":"d"}]}}`))
	}))
	defer brave.Close()

	var buf bytes.Buffer
	notice := log.New("notice", "web_search", true, &buf)

	orch, err := NewOrchestrator(Options{
		ExaKey:       "fake",
		BraveKey:     "fake",
		Provider:     "auto",
		Client:       httpx.New(),
		ExaBaseURL:   exa.URL,
		BraveBaseURL: brave.URL,
		Notice:       notice,
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}
	if _, err := orch.Search(context.Background(), Query{Terms: "context cancellation"}); err != nil {
		t.Fatalf("orch.Search: %v", err)
	}

	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &rec); err != nil {
		t.Fatalf("verbose stderr is not valid JSON: %v\n%s", err, buf.String())
	}
	if rec["module"] != "web_search" {
		t.Errorf("module = %v, want \"web_search\"", rec["module"])
	}
	if rec["level"] != "notice" {
		t.Errorf("level = %v, want \"notice\"", rec["level"])
	}
	msg, _ := rec["msg"].(string)
	if strings.HasPrefix(msg, "notice: ") {
		t.Errorf("msg = %q; verbose path should not embed the level prefix", msg)
	}
	if strings.HasSuffix(msg, "\n") {
		t.Errorf("msg = %q; verbose path should not embed a trailing newline", msg)
	}
}
