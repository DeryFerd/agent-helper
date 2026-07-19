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

func TestRootCommand_RegistersExpectedSubcommands(t *testing.T) {
	root := NewRootCommand()
	want := map[string]bool{
		"web_search":        false,
		"people_search":     false,
		"company_search":    false,
		"exa_agent_run":     false,
		"tallinn_transport": false,
		"weather":           false,
	}
	for _, c := range root.Commands() {
		want[c.Name()] = true
	}
	for name, found := range want {
		if !found {
			t.Errorf("command %q not registered on root", name)
		}
	}
}

// TestRootCommand_HasVerboseFlag verifies the --verbose/-v persistent flag
// is registered on the root command. The flag is read at RunE time by each
// module to switch its notice sink into JSON-record mode.
func TestRootCommand_HasVerboseFlag(t *testing.T) {
	root := NewRootCommand()
	f := root.PersistentFlags().Lookup("verbose")
	if f == nil {
		t.Fatal("verbose flag not registered on root")
	}
	if f.Shorthand != "v" {
		t.Errorf("verbose shorthand = %q, want \"v\"", f.Shorthand)
	}
	if f.DefValue != "false" {
		t.Errorf("verbose default = %q, want \"false\"", f.DefValue)
	}
}
