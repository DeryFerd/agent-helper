package agentrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/config"
)

// isolateConfig points the key-file loader at a nonexistent path so tests never
// pick up a real ~/.config/agent-helper/env on the host machine.
func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfigPath, filepath.Join(t.TempDir(), "no-such-file"))
}

func runCmd(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewCommand()
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errBuf.String(), err
}

func TestCommand_EmptyQuery(t *testing.T) {
	isolateConfig(t)
	_, _, err := runCmd(t)
	var ue *clierr.UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("want UsageError, got %v", err)
	}
}

func TestCommand_MissingKeyIsConfigError(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EXA_API_KEY", "")
	_, _, err := runCmd(t, "some query")
	var ce *clierr.ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want ConfigError, got %v", err)
	}
}

func TestCommand_InvalidEffort(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EXA_API_KEY", "secret")
	_, _, err := runCmd(t, "--effort", "turbo", "q")
	var ue *clierr.UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("want UsageError for bad effort, got %v", err)
	}
}

func TestCommand_InvalidSchema(t *testing.T) {
	isolateConfig(t)
	t.Setenv("EXA_API_KEY", "secret")
	_, _, err := runCmd(t, "--schema", "{not json", "q")
	var ue *clierr.UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("want UsageError for bad schema, got %v", err)
	}
}

func TestCommand_HappyPath(t *testing.T) {
	isolateConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Complete on create so no polling delay is incurred.
		_, _ = w.Write([]byte(`{"id":"run_ok","status":"completed","output":{"structured":{"companies":["Acme"]}},"costDollars":{"total":0.12}}`))
	}))
	defer srv.Close()

	t.Setenv("EXA_API_KEY", "secret")
	t.Setenv(envExaAgentBaseURL, srv.URL)

	out, _, err := runCmd(t, "find companies")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "run_ok") || !strings.Contains(out, "completed") {
		t.Errorf("output missing run header: %q", out)
	}
	if !strings.Contains(out, "$0.1200") {
		t.Errorf("output missing cost: %q", out)
	}
	if !strings.Contains(out, `"companies"`) {
		t.Errorf("output missing structured body: %q", out)
	}
}

func TestCommand_SchemaFileThroughCommand(t *testing.T) {
	isolateConfig(t)

	schemaContent := `{"type":"object","properties":{"name":{"type":"string"}}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req runRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if req.OutputSchema == nil {
			t.Error("outputSchema should not be nil when --schema is provided")
		}
		_, _ = w.Write([]byte(`{"id":"run_schema","status":"completed","output":{"text":"ok"}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "person.json")
	if err := os.WriteFile(schemaPath, []byte(schemaContent), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EXA_API_KEY", "secret")
	t.Setenv(envExaAgentBaseURL, srv.URL)

	out, _, err := runCmd(t, "--schema", "@"+schemaPath, "find people")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "run_schema") {
		t.Errorf("output missing run id: %q", out)
	}
}

func TestCommand_HappyPathJSON(t *testing.T) {
	isolateConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"run_j","status":"completed","output":{"structured":{"n":1}},"costDollars":{"total":0.01}}`))
	}))
	defer srv.Close()

	t.Setenv("EXA_API_KEY", "secret")
	t.Setenv(envExaAgentBaseURL, srv.URL)

	out, _, err := runCmd(t, "--json", "q")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var got Run
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	if got.ID != "run_j" || got.Status != statusCompleted {
		t.Errorf("decoded run = %+v", got)
	}
}

func TestResolveSchema(t *testing.T) {
	// Default when empty.
	got, err := resolveSchema("")
	if err != nil || string(got) != `{"type":"object"}` {
		t.Fatalf("default schema = %s, err=%v", got, err)
	}

	// Inline JSON passes through.
	got, err = resolveSchema(`{"type":"array"}`)
	if err != nil || string(got) != `{"type":"array"}` {
		t.Fatalf("inline schema = %s, err=%v", got, err)
	}

	// Invalid JSON is a usage error.
	if _, err := resolveSchema("nope"); err == nil {
		t.Error("want error for invalid inline schema")
	}

	// @file reads the file.
	dir := t.TempDir()
	path := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(path, []byte(`{"type":"object","properties":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = resolveSchema("@" + path)
	if err != nil || !strings.Contains(string(got), "properties") {
		t.Fatalf("@file schema = %s, err=%v", got, err)
	}

	// Missing file is a usage error.
	if _, err := resolveSchema("@" + filepath.Join(dir, "missing.json")); err == nil {
		t.Error("want error for missing schema file")
	}
}

func TestCleanSources(t *testing.T) {
	got := cleanSources([]string{"fiber", " ", "  similarweb ", ""})
	want := []string{"fiber", "similarweb"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("cleanSources = %v, want %v", got, want)
	}
	if cleanSources([]string{"", "  "}) != nil {
		t.Error("all-blank sources should clean to nil")
	}
}

// TestResolveSchema_RejectsOversizedFile is the regression test for the
// --schema @file size cap: a path that resolves to a file larger than
// maxSchemaFileBytes (1 MiB) must be rejected with a usage error before
// the contents are loaded into memory, so a mistyped path can't allocate
// gigabytes or ship a local file to the upstream provider.
func TestResolveSchema_RejectsOversizedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.json")
	// One byte over the cap, with content that would otherwise be valid
	// JSON so the size check is the only thing that can reject it.
	body := make([]byte, maxSchemaFileBytes+1)
	for i := range body {
		body[i] = ' '
	}
	body[0] = '{'
	body[len(body)-1] = '}'
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := resolveSchema("@" + path)
	if err == nil {
		t.Fatalf("resolveSchema accepted %d-byte file; want usage error", len(body))
	}
	var ue *clierr.UsageError
	if !errors.As(err, &ue) {
		t.Errorf("error = %v (%T); want UsageError", err, err)
	}
	if !strings.Contains(err.Error(), "exceeds limit") {
		t.Errorf("error %q should mention size limit", err)
	}
}

// TestResolveSchema_AcceptsFileAtCapBoundary is the positive boundary test:
// a file of exactly maxSchemaFileBytes must still be accepted (the cap is
// inclusive, not strict-greater).
func TestResolveSchema_AcceptsFileAtCapBoundary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "schema.json")
	body := make([]byte, maxSchemaFileBytes)
	for i := range body {
		body[i] = ' '
	}
	body[0] = '{'
	body[len(body)-1] = '}'
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := resolveSchema("@" + path)
	if err != nil {
		t.Fatalf("resolveSchema rejected %d-byte file at the boundary: %v", maxSchemaFileBytes, err)
	}
	if len(got) != maxSchemaFileBytes {
		t.Errorf("decoded schema length = %d, want %d", len(got), maxSchemaFileBytes)
	}
}
