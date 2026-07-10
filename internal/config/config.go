// Package config resolves runtime configuration from the environment, with an
// optional key file as a fallback. No secrets or PII are ever hardcoded,
// defaulted, or logged.
//
// It is deliberately service-agnostic: it does NOT know about any specific API
// key or endpoint. Each module reads only the variables it needs via Config.Get
// and validates them itself, so the CLI runs — and every other module keeps
// working — even when a given service's key is unset. Adding a module never
// requires editing this package.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Cross-cutting environment variables owned by the CLI itself. Service-specific
// variables (API keys, endpoint overrides) live in their owning modules and are
// read through Config.Get.
const (
	EnvTimeout    = "AGENT_HELPER_TIMEOUT" // optional: request timeout as a Go duration
	EnvConfigPath = "AGENT_HELPER_CONFIG"  // optional: override the key-file location
)

// DefaultTimeout bounds a single web_search invocation (Exa + any fallback).
const DefaultTimeout = 20 * time.Second

// Config resolves settings from the environment, falling back to a key file. It
// never fails and requires no specific key: a missing variable resolves to "".
type Config struct {
	Timeout time.Duration

	file map[string]string // parsed key file; the real environment still wins in Get
}

// Load reads the key file and resolves the cross-cutting settings. It does not
// read or require any service key — use Get for those.
func Load() Config {
	c := Config{file: loadKeyFile(ConfigPath())}
	c.Timeout = parseDuration(c.Get(EnvTimeout), DefaultTimeout)
	return c
}

// Get resolves an environment variable by name: the real environment wins, else
// the key file, else "". This is how modules read their own API keys and endpoint
// overrides without this package hardcoding any service.
func (c Config) Get(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return c.file[name]
}

// ConfigPath returns the key-file location: $AGENT_HELPER_CONFIG if set, else
// $XDG_CONFIG_HOME/agent-helper/env, else ~/.config/agent-helper/env.
func ConfigPath() string {
	if p := os.Getenv(EnvConfigPath); p != "" {
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "agent-helper", "env")
}

// loadKeyFile parses a KEY=VALUE file into a map. Missing or unreadable files
// yield an empty map (the file is optional). Blank lines and #-comments are
// skipped; an optional leading "export " and surrounding quotes are stripped.
func loadKeyFile(path string) map[string]string {
	m := map[string]string{}
	if path == "" {
		return m
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return m
	}
	warnLoosePerms(path)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		m[key] = unquote(strings.TrimSpace(val))
	}
	return m
}

// warnLoosePerms nags (once per invocation, ssh-style) when the key file is
// readable by group or others: it holds API keys. Windows has no meaningful
// Unix permission bits, so the check is skipped there.
func warnLoosePerms(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(os.Stderr, "warning: %s is readable by other users (mode %04o); run: chmod 600 %s\n",
			path, fi.Mode().Perm(), path)
	}
}

func unquote(s string) string {
	if len(s) >= 2 {
		if c := s[0]; (c == '"' || c == '\'') && s[len(s)-1] == c {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseDuration(v string, def time.Duration) time.Duration {
	if v == "" {
		return def
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d
	}
	return def
}
