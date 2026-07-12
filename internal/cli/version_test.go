package cli

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// TestVersionSubcommandText runs the `version` subcommand and asserts the
// human-readable output mentions the build version, the embedded commit
// (when set), and the Go runtime version. The text shape is intentionally
// simple: three labeled lines, no decoration, so an agent (or a human) can
// grep it.
func TestVersionSubcommandText(t *testing.T) {
	root := NewRootCommand()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(version): %v", err)
	}

	got := out.String()
	for _, want := range []string{"version:", "commit:", "go version:"} {
		if !strings.Contains(got, want) {
			t.Errorf("text output missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, runtime.Version()) {
		t.Errorf("text output missing Go runtime version %q:\n%s", runtime.Version(), got)
	}
}

// TestVersionSubcommandJSON runs `version --json` and asserts the document
// decodes to a known shape with the four documented fields. An agent can
// parse this directly with `jq '.commit'` etc.
func TestVersionSubcommandJSON(t *testing.T) {
	root := NewRootCommand()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"version", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(version --json): %v", err)
	}

	// output.JSON writes a trailing newline.
	var got map[string]string
	if err := json.Unmarshal(bytes.TrimRight(out.Bytes(), "\n"), &got); err != nil {
		t.Fatalf("version --json output is not a JSON object: %v\n%s", err, out.String())
	}
	for _, key := range []string{"version", "commit", "date", "go_version"} {
		if _, ok := got[key]; !ok {
			t.Errorf("version --json missing %q field; got keys: %v", key, mapKeys(got))
		}
	}
	if got["go_version"] != runtime.Version() {
		t.Errorf("go_version = %q, want %q", got["go_version"], runtime.Version())
	}
}

// TestVersionFlagShortcut verifies `agent-helper -V` resolves the same way
// as `agent-helper --version`. Cobra wires the short flag automatically
// when root.Version is set AND -v is free; this CLI uses -v for --verbose,
// so the shorthand is suppressed. The test asserts the long form works.
func TestVersionFlagShortcut(t *testing.T) {
	root := NewRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(--version): %v", err)
	}
	got := out.String()
	// Cobra's default version template prints "<use> version <version>".
	// We just need to confirm the version value (the build variable) is in
	// the output and the word "version" is present.
	if !strings.Contains(got, "version") {
		t.Errorf("--version output missing 'version' word: %q", got)
	}
	if !strings.Contains(got, root.Version) {
		t.Errorf("--version output missing version value %q: %q", root.Version, got)
	}
}

// mapKeys is a tiny helper for nicer assertion failures.
func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// _ keeps the output import used (some test setups need it).
var _ = output.JSON
