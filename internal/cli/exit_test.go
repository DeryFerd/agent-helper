package cli

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/search"
)

func TestExitCodeFor(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, ExitOK},
		{"usage", &search.UsageError{Msg: "x"}, ExitUsage},
		{"config", &search.ConfigError{Msg: "x"}, ExitConfig},
		{"no-provider", search.ErrNoProvider, ExitConfig},
		{"canceled", context.Canceled, ExitCanceled},
		{"unknown-command", errors.New(`unknown command "bogus" for "agent-helper"`), ExitUsage},
		{"runtime", errors.New("boom"), ExitError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExitCodeFor(tc.err); got != tc.want {
				t.Errorf("ExitCodeFor(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}

func TestHandle_WritesToStderr(t *testing.T) {
	var buf bytes.Buffer
	code := Handle(errors.New("boom"), &buf)
	if code != ExitError {
		t.Errorf("code = %d, want %d", code, ExitError)
	}
	if got := buf.String(); got != "error: boom\n" {
		t.Errorf("stderr = %q", got)
	}
}

func TestHandle_NilNoOutput(t *testing.T) {
	var buf bytes.Buffer
	if code := Handle(nil, &buf); code != ExitOK {
		t.Errorf("code = %d, want 0", code)
	}
	if buf.Len() != 0 {
		t.Errorf("stderr should be empty, got %q", buf.String())
	}
}

func TestRootCommand_RegistersWebSearch(t *testing.T) {
	root := NewRootCommand()
	var found bool
	for _, c := range root.Commands() {
		if c.Name() == "web_search" {
			found = true
		}
	}
	if !found {
		t.Error("web_search command not registered on root")
	}
}
