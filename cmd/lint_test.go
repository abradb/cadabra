package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// lintProject writes a PostgreSQL project whose table has no primary key and whose index
// breaks a naming rule configured as an error.
func lintProject(t *testing.T, extra string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"db.cadabra": `db "postgres" {
  host = "localhost"
  name = "app"
}
`,
		"schema.cadabra": `lint {
  rule "naming/index-name" {
    severity = "error"
    pattern  = "^idx_"
  }
}
table "events" {
  column "msg" { type = text }
  index "by_msg" { columns = ["msg"] }
}
` + extra,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runWithOutput runs the command line and returns its exit code, stdout and stderr, then
// puts back the flags of the commands it may have changed.
func runWithOutput(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	defer func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		schemaDir = "."
		for _, c := range []*cobra.Command{validateCmd, planCmd, applyCmd, visualizeCmd} {
			c.Flags().VisitAll(func(f *pflag.Flag) {
				if sv, ok := f.Value.(pflag.SliceValue); ok {
					_ = sv.Replace(nil)
				} else {
					_ = f.Value.Set(f.DefValue)
				}
				f.Changed = false
			})
		}
	}()
	code := run(args, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestValidate_WithoutLintUnchanged(t *testing.T) {
	dir := lintProject(t, "")
	code, stdout, stderr := runWithOutput(t, "validate", "--schema-dir", dir)
	if code != 0 || !strings.Contains(stdout, "Success! 1 table(s) validated.") || strings.Contains(stdout, "Lint") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

func TestValidate_Lint(t *testing.T) {
	dir := lintProject(t, "")
	code, stdout, stderr := runWithOutput(t, "validate", "--schema-dir", dir, "--lint")
	if code != 1 || !strings.Contains(stderr, "lint found 1 error (--lint-fail-on=error)") {
		t.Errorf("exit %d\nstderr:\n%s", code, stderr)
	}
	for _, want := range []string{"Lint: 1 error, 1 warning", "naming/index-name", "schema/no-primary-key", "Fix:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}

	if code, _, stderr := runWithOutput(t, "validate", "--schema-dir", dir, "--lint-fail-on", "none"); code != 0 {
		t.Errorf("--lint-fail-on none: exit %d\n%s", code, stderr)
	}
	if code, _, _ := runWithOutput(t, "validate", "--schema-dir", dir, "--lint", "--lint-fail-on", "bogus"); code != 1 {
		t.Errorf("an invalid --lint-fail-on should fail")
	}

	code, stdout, _ = runWithOutput(t, "validate", "--schema-dir", dir, "--format-json", "--lint-fail-on", "warning")
	var out struct {
		Lint []struct {
			Rule, Severity, Object, Message, Fix string
		} `json:"lint"`
		LintSuppressed []any `json:"lint_suppressed"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("%v:\n%s", err, stdout)
	}
	if code != 1 || len(out.Lint) != 2 || out.Lint[0].Rule != "schema/no-primary-key" || out.Lint[1].Severity != "error" ||
		out.LintSuppressed == nil {
		t.Errorf("exit %d, %+v", code, out)
	}
}

func TestValidate_InvalidLintSettings(t *testing.T) {
	dir := lintProject(t, `lint {
  rule "nope" {}
}`)
	code, _, stderr := runWithOutput(t, "validate", "--schema-dir", dir)
	if code != 1 || !strings.Contains(stderr, "only one lint block") {
		t.Errorf("exit %d\n%s", code, stderr)
	}
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "schema.cadabra"), []byte(`lint {
  rule "nope" {}
}`), 0o644)
	code, _, stderr = runWithOutput(t, "validate", "--schema-dir", dir)
	if code != 1 || !strings.Contains(stderr, `lint rule "nope" is not a rule cadabra knows`) {
		t.Errorf("unknown rules are errors without --lint too: exit %d\n%s", code, stderr)
	}
}

func TestPlan_LintFailOn(t *testing.T) {
	dir := lintProject(t, "")
	// Without --lint-fail-on, findings don't change the exit code.
	code, stdout, stderr := runWithOutput(t, "plan", "--schema-dir", dir, "--sql-only")
	if code != 0 || !strings.Contains(stdout, "Lint: 1 error, 1 warning") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	code, _, stderr = runWithOutput(t, "plan", "--schema-dir", dir, "--sql-only", "--lint-fail-on", "error")
	if code != 1 || !strings.Contains(stderr, "lint found 1 error") {
		t.Errorf("exit %d\n%s", code, stderr)
	}
	code, stdout, _ = runWithOutput(t, "plan", "--schema-dir", dir, "--sql-only", "--format-json", "--lint-fail-on", "warning")
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != 1 || out["lint"] == nil {
		t.Errorf("exit %d, %v:\n%s", code, err, stdout)
	}
	code, _, stderr = runWithOutput(t, "plan", "--schema-dir", dir, "--lint-fail-on", "sometimes")
	if code != 1 || !strings.Contains(stderr, "Usage:") {
		t.Errorf("an invalid --lint-fail-on is a usage error: exit %d\n%s", code, stderr)
	}
}

// apply --lint-fail-on refuses a plan with findings before it connects or changes anything.
func TestApply_LintFailOn(t *testing.T) {
	dir := lintProject(t, "")
	stateFile := filepath.Join(dir, "state.json") // doesn't exist: an empty database, no connection
	code, stdout, stderr := runWithOutput(t, "apply", "--schema-dir", dir, "--state-file", stateFile,
		"--auto-approve", "--lint-fail-on", "error")
	if code != 1 || !strings.Contains(stderr, "apply refused, nothing was changed: lint found 1 error") ||
		!strings.Contains(stdout, "naming/index-name") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("the state file should not be written: %v", err)
	}
}
