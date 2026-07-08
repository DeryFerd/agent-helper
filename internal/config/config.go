// Package config loads runtime configuration from the environment, with an
// optional key file as a fallback. No secrets or PII are ever hardcoded,
// defaulted, or logged.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Environment variables read by the CLI.
const (
	EnvExaKey          = "EXA_API_KEY"
	EnvBraveKey        = "BRAVE_API_KEY"
	EnvTimeout         = "AGENT_HELPER_TIMEOUT"
	EnvExaBaseURL      = "EXA_BASE_URL"        // optional: override the Exa /search endpoint (proxy/self-host/testing)
	EnvExaAgentBaseURL = "EXA_AGENT_BASE_URL"  // optional: override the Exa Agent /agent/runs endpoint
	EnvBraveBaseURL    = "BRAVE_BASE_URL"      // optional: override the Brave endpoint
	EnvConfigPath      = "AGENT_HELPER_CONFIG" // optional: override the key-file location
)

// DefaultTimeout bounds a single web_search invocation (Exa + any fallback).
const DefaultTimeout = 20 * time.Second

// Config holds resolved settings.
type Config struct {
	ExaAPIKey       string
	BraveAPIKey     string
	Timeout         time.Duration
	ExaBaseURL      string // empty = use the default Exa /search endpoint
	ExaAgentBaseURL string // empty = use the default Exa /agent/runs endpoint
	BraveBaseURL    string // empty = use the default Brave endpoint
}

// Load resolves configuration. For each setting the real environment takes
// precedence; anything unset falls back to the key file (see ConfigPath). It
// never fails: missing values yield empty strings, which callers validate.
func Load() Config {
	file := loadKeyFile(ConfigPath())
	get := func(key string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return file[key]
	}
	return Config{
		ExaAPIKey:       get(EnvExaKey),
		BraveAPIKey:     get(EnvBraveKey),
		Timeout:         parseDuration(get(EnvTimeout), DefaultTimeout),
		ExaBaseURL:      get(EnvExaBaseURL),
		ExaAgentBaseURL: get(EnvExaAgentBaseURL),
		BraveBaseURL:    get(EnvBraveBaseURL),
	}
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
