package agentrun

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bepitulaz/agent-helper/internal/clierr"
)

func TestParseRetryAfter(t *testing.T) {
	if d := parseRetryAfter("3"); d != 3*time.Second {
		t.Errorf("seconds form = %v, want 3s", d)
	}
	if d := parseRetryAfter(""); d != 0 {
		t.Errorf("empty = %v, want 0", d)
	}
	if d := parseRetryAfter("junk"); d != 0 {
		t.Errorf("junk = %v, want 0", d)
	}
	if d := parseRetryAfter("-5"); d != 0 {
		t.Errorf("negative = %v, want 0", d)
	}
	if d := parseRetryAfter("3600"); d != maxRetryAfter {
		t.Errorf("huge value = %v, want clamp to %v", d, maxRetryAfter)
	}
	future := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(future); d <= 0 || d > 5*time.Second {
		t.Errorf("http-date form = %v, want (0, 5s]", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(past); d != 0 {
		t.Errorf("past http-date = %v, want 0", d)
	}
}

func TestNextInterval(t *testing.T) {
	c := &Client{pollEvery: 2 * time.Second}
	if got := c.nextInterval(2 * time.Second); got != 4*time.Second {
		t.Errorf("2s doubles to %v, want 4s", got)
	}
	if got := c.nextInterval(10 * time.Second); got != maxPollInterval {
		t.Errorf("10s doubles to %v, want cap %v", got, maxPollInterval)
	}
	// A configured base above the cap stays put rather than shrinking.
	c = &Client{pollEvery: 30 * time.Second}
	if got := c.nextInterval(30 * time.Second); got != 30*time.Second {
		t.Errorf("oversized base grew/shrank to %v, want 30s", got)
	}
}

func TestRetryAfterOf(t *testing.T) {
	te := &transientError{err: errors.New("x"), retryAfter: 7 * time.Second}
	if d := retryAfterOf(te); d != 7*time.Second {
		t.Errorf("retryAfterOf(transient) = %v, want 7s", d)
	}
	if d := retryAfterOf(errors.New("plain")); d != 0 {
		t.Errorf("retryAfterOf(plain) = %v, want 0", d)
	}
}

func TestResolveSchema_RejectsNonJSONFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.txt")
	if err := os.WriteFile(path, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := resolveSchema("@" + path)
	var ue *clierr.UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v, want UsageError", err)
	}
	if !strings.Contains(err.Error(), ".json") {
		t.Errorf("error should mention the .json requirement: %v", err)
	}
}
