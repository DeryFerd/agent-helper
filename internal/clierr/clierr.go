// Package clierr defines the error types whose Go type determines a module's
// process exit code. They live here — not inside any one module — so every
// module and the exit-code mapper agree on them without importing each other.
package clierr

// UsageError signals a bad invocation (missing query, bad flag, invalid option).
// It maps to the usage exit code.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// ConfigError is a user-fixable misconfiguration (a missing key, an unknown
// provider). It maps to the config exit code.
type ConfigError struct{ Msg string }

func (e *ConfigError) Error() string { return e.Msg }
