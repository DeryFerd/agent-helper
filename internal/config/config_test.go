package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad_FileFallbackAndEnvPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "env")
	content := "" +
		"# a comment\n" +
		"EXA_API_KEY=from-file\n" +
		"export BRAVE_API_KEY=\"brave-file\"\n" +
		"AGENT_HELPER_TIMEOUT=5s\n" +
		"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvConfigPath, path)
	t.Setenv(EnvExaKey, "from-env") // real env should win over the file
	t.Setenv(EnvBraveKey, "")       // empty → fall back to the file

	cfg := Load()
	if cfg.ExaAPIKey != "from-env" {
		t.Errorf("ExaAPIKey = %q, want env to win (from-env)", cfg.ExaAPIKey)
	}
	if cfg.BraveAPIKey != "brave-file" {
		t.Errorf("BraveAPIKey = %q, want file value (quotes + export stripped)", cfg.BraveAPIKey)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("Timeout = %v, want 5s from file", cfg.Timeout)
	}
}

func TestLoad_MissingFileIsFine(t *testing.T) {
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "does-not-exist"))
	t.Setenv(EnvExaKey, "")
	t.Setenv(EnvBraveKey, "")
	cfg := Load()
	if cfg.ExaAPIKey != "" || cfg.BraveAPIKey != "" {
		t.Errorf("expected empty keys with no env and no file, got %+v", cfg)
	}
	if cfg.Timeout != DefaultTimeout {
		t.Errorf("Timeout = %v, want default", cfg.Timeout)
	}
}
