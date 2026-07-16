package search

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/config"
)

// isolateConfig points the key-file loader at a nonexistent path so tests never
// pick up a real ~/.config/agent-helper/env on the host machine.
func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfigPath, filepath.Join(t.TempDir(), "no-such-file"))
}

func TestCommand_EmptyQuery(t *testing.T) {
	isolateConfig(t)
	cmd := NewCommand()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("want UsageError, got %v", err)
	}
}

func TestCommand_ForcedProviderMissingKey(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EXA_API_KEY", "")
	cmd := NewCommand()
	cmd.SetArgs([]string{"--provider", "exa", "hello world"})
	err := cmd.Execute()
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want ConfigError, got %v", err)
	}
}

func TestCommand_NoProviderConfigured(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EXA_API_KEY", "")
	t.Setenv("BRAVE_API_KEY", "")
	cmd := NewCommand()
	cmd.SetArgs([]string{"something"})
	err := cmd.Execute()
	if !errors.Is(err, ErrNoProvider) {
		t.Fatalf("want ErrNoProvider, got %v", err)
	}
}

func TestCommand_QueryTooLong(t *testing.T) {
	isolateConfig(t)
	// Build a query that exceeds maxQueryLength (2048)
	longQuery := make([]byte, 2049)
	for i := range longQuery {
		longQuery[i] = 'a'
	}
	cmd := NewCommand()
	cmd.SetArgs([]string{string(longQuery)})
	err := cmd.Execute()
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("want UsageError for query too long, got %v", err)
	}
	if ue.Msg != "search query too long (max 2048 characters)" {
		t.Errorf("want specific message, got %q", ue.Msg)
	}
}

