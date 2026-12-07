package lint

import (
	"fmt"
	"io"
	"strings"

	"github.com/fatih/color"
)

var (
	red    = color.New(color.FgRed)
	yellow = color.New(color.FgYellow)
	bold   = color.New(color.Bold)
)

// Format writes a result for a person to read: a summary line, then each finding with
// its rule, severity, object, message and fix, then the suppressed ones, one line each.
// shownAbove maps rules whose findings the output already showed in another form (such
// as plan's list of destructive changes) to where, so they are counted but not repeated.
// It writes nothing for an empty result unless always is set.
func Format(w io.Writer, r Result, shownAbove map[string]string, always bool) {
	if len(r.Findings) == 0 && len(r.Suppressed) == 0 {
		if always {
			fmt.Fprintln(w, "Lint: no problems found.")
		}
		return
	}
	parts := []string{count(r.Count(Error), "error", "errors"), count(r.Count(Warning), "warning", "warnings")}
	if n := len(r.Suppressed); n > 0 {
		parts = append(parts, fmt.Sprintf("%d suppressed", n))
	}
	bold.Fprintf(w, "Lint: %s\n", strings.Join(parts, ", "))

	summarized := map[string]bool{}
	for _, f := range r.Findings {
		c := yellow
		if f.Severity == Error {
			c = red
		}
		if where, ok := shownAbove[f.Rule]; ok {
			if summarized[f.Rule] {
				continue
			}
			summarized[f.Rule] = true
			n := 0
			for _, g := range r.Findings {
				if g.Rule == f.Rule {
					n++
				}
			}
			fmt.Fprintln(w, "")
			c.Fprintf(w, "  %-7s %s: %s, %s\n", f.Severity, f.Rule, count(n, "finding", "findings"), where)
			continue
		}
		fmt.Fprintln(w, "")
		object := clean(f.Object)
		if f.Source != "" {
			object += " (" + clean(f.Source) + ")"
		}
		c.Fprintf(w, "  %-7s %s: %s\n", f.Severity, f.Rule, object)
		fmt.Fprintf(w, "          %s\n", clean(f.Message))
		if f.Fix != "" {
			fmt.Fprintf(w, "          Fix: %s\n", clean(f.Fix))
		}
	}
	if len(r.Suppressed) > 0 {
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, "  Suppressed by lint_ignore:")
		for _, f := range r.Suppressed {
			fmt.Fprintf(w, "    %s: %s: %s\n", f.Rule, clean(f.Object), clean(f.Reason))
		}
	}
}

// clean makes text from the schema files safe to print on a terminal or in a CI log:
// a newline becomes a space, and other control characters (such as the escape that
// starts an ANSI sequence, which could hide or rewrite lines) are shown escaped, as
// \x1b. JSON output escapes them itself.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, "\\x%02x", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
