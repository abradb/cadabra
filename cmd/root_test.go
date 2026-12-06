package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var stderr bytes.Buffer
	rootCmd.SetErr(&stderr)
	defer rootCmd.SetErr(nil)
	code := run(args, &stderr)
	schemaDir = "."
	return code, stderr.String()
}

// A command that fails prints its error once, without the usage.
func TestRun_ErrorPrintedOnce(t *testing.T) {
	code, out := runCLI(t, "validate", "--schema-dir", t.TempDir())
	if code != 1 {
		t.Errorf("exit code = %d", code)
	}
	if strings.Count(out, "no .cadabra files found") != 1 {
		t.Errorf("error should be printed once:\n%s", out)
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("a failed command is not a usage error:\n%s", out)
	}
}

// A wrong command line prints the error once, then the usage.
func TestRun_UsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"plan", "--no-such-flag"},
		{"inspect"},
		{"no-such-command"},
		{"convert"},
	} {
		code, out := runCLI(t, args...)
		if code != 1 {
			t.Errorf("%v: exit code = %d", args, code)
		}
		if strings.Count(out, "Error:") != 1 || strings.Count(out, "Usage:") != 1 {
			t.Errorf("%v: want one error and one usage:\n%s", args, out)
		}
	}
}
