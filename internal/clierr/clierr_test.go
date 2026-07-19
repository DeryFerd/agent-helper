package clierr

import (
	"errors"
	"testing"
)

func TestUsageError_ImplementsError(t *testing.T) {
	err := &UsageError{Msg: "bad flag"}
	if got := err.Error(); got != "bad flag" {
		t.Errorf("Error() = %q, want %q", got, "bad flag")
	}
}

func TestUsageError_MatchesAs(t *testing.T) {
	err := error(&UsageError{Msg: "x"})
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Error("errors.As should match *UsageError")
	}
}

func TestUsageError_NilMsg(t *testing.T) {
	err := &UsageError{}
	if got := err.Error(); got != "" {
		t.Errorf("empty UsageError should have empty message, got %q", got)
	}
}

func TestConfigError_ImplementsError(t *testing.T) {
	err := &ConfigError{Msg: "missing key"}
	if got := err.Error(); got != "missing key" {
		t.Errorf("Error() = %q, want %q", got, "missing key")
	}
}

func TestConfigError_MatchesAs(t *testing.T) {
	err := error(&ConfigError{Msg: "x"})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Error("errors.As should match *ConfigError")
	}
}

func TestConfigError_NilMsg(t *testing.T) {
	err := &ConfigError{}
	if got := err.Error(); got != "" {
		t.Errorf("empty ConfigError should have empty message, got %q", got)
	}
}

func TestUsageError_DoesNotMatchConfigError(t *testing.T) {
	err := error(&UsageError{Msg: "x"})
	var ce *ConfigError
	if errors.As(err, &ce) {
		t.Error("*UsageError should not match *ConfigError")
	}
}

func TestConfigError_DoesNotMatchUsageError(t *testing.T) {
	err := error(&ConfigError{Msg: "x"})
	var ue *UsageError
	if errors.As(err, &ue) {
		t.Error("*ConfigError should not match *UsageError")
	}
}
