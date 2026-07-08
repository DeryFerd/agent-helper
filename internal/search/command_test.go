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
