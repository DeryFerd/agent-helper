package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGet_FileFallbackAndEnvPrecedence(t *testing.T) {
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
	t.Setenv("EXA_API_KEY", "from-env") // real env should win over the file
	t.Setenv("BRAVE_API_KEY", "")       // empty → fall back to the file

	cfg := Load()
	if got := cfg.Get("EXA_API_KEY"); got != "from-env" {
		t.Errorf("Get(EXA_API_KEY) = %q, want env to win (from-env)", got)
	}
	if got := cfg.Get("BRAVE_API_KEY"); got != "brave-file" {
		t.Errorf("Get(BRAVE_API_KEY) = %q, want file value (quotes + export stripped)", got)
	}
	// A variable this package has never heard of still resolves from env/file —
	// that's the point: modules bring their own keys.
	t.Setenv("SOME_FUTURE_MODULE_KEY", "xyz")
	if got := cfg.Get("SOME_FUTURE_MODULE_KEY"); got != "xyz" {
		t.Errorf("Get(unknown-but-set) = %q, want xyz", got)
	}
	if got := cfg.Get("NEVER_SET_ANYWHERE"); got != "" {
		t.Errorf("Get(unset) = %q, want empty", got)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("Timeout = %v, want 5s from file", cfg.Timeout)
	}
}

func TestLoad_MissingFileIsFine(t *testing.T) {
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "does-not-exist"))
	t.Setenv("EXA_API_KEY", "")
	t.Setenv("BRAVE_API_KEY", "")
	cfg := Load()
	if cfg.Get("EXA_API_KEY") != "" || cfg.Get("BRAVE_API_KEY") != "" {
		t.Errorf("expected empty keys with no env and no file")
	}
	if cfg.Timeout != DefaultTimeout {
		t.Errorf("Timeout = %v, want default", cfg.Timeout)
	}
}
