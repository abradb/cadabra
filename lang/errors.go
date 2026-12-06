package lang

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

// formatDiagnostics formats HCL errors one per line, each starting with its file, line
// and column, followed by a hint when the mistake is a common one cadabra recognizes.
// Diagnostics that only repeat an earlier error at the same place are left out.
func formatDiagnostics(diags hcl.Diagnostics) string {
	var lines []string
	seen := map[string]bool{}
	for _, d := range diags {
		if d.Severity != hcl.DiagError {
			continue
		}
		where := ""
		if d.Subject != nil {
			where = fmt.Sprintf("%s:%d,%d", d.Subject.Filename, d.Subject.Start.Line, d.Subject.Start.Column)
			if seen[where] {
				continue
			}
			seen[where] = true
		}
		msg := d.Summary
		if d.Detail != "" {
			msg += "; " + d.Detail
		}
		if where != "" {
			msg = where + ": " + msg
		}
		if hint := diagnosticHint(d); hint != "" {
			msg += "\n  Hint: " + hint
		}
		lines = append(lines, msg)
	}
	if len(lines) == 0 {
		return diags.Error()
	}
	return strings.Join(lines, "\n")
}

var (
	unknownVariableRe = regexp.MustCompile(`There is no variable named "([^"]+)"`)
	unknownFunctionRe = regexp.MustCompile(`There is no function named "([^"]+)"`)
	unsupportedArgRe  = regexp.MustCompile(`An argument named "([^"]+)" is not expected here`)
	envNotSetRe       = regexp.MustCompile(`environment variable "([^"]+)" is not set`)
)

// argumentHints explains attributes people often reach for that cadabra spells
// differently or doesn't have.
var argumentHints = map[string]string{
	"nullable":       "columns allow NULL unless they set not_null = true",
	"null":           "columns allow NULL unless they set not_null = true",
	"required":       "use not_null = true",
	"primary":        "use primary_key = true",
	"pk":             "use primary_key = true",
	"auto_increment": `use type = serial (or bigserial), or an integer type with generated = "by_default"`,
	"autoincrement":  `use type = serial (or bigserial), or an integer type with generated = "by_default"`,
	"identity":       `use generated = "always" or generated = "by_default"`,
	"generated_as":   `for a computed column, use computed = "<expression>" with stored = true`,
	"expression":     `for a computed column, use computed = "<expression>" with stored = true`,
	"as":             `for a computed column, use computed = "<expression>" with stored = true`,
	"virtual":        `computed columns are virtual unless they set stored = true (MySQL only)`,
	"length":         `put the length in the type: type = "varchar(255)"`,
	"size":           `put the length in the type: type = "varchar(255)"`,
	"references":     "in a column, declare a foreign_key block in the table instead",
	"foreign_key":    "declare a foreign_key block in the table instead",
	"index":          "declare an index block in the table, or set unique = true on the column",
	"default_value":  "use default",
	"description":    "use comment",
	"check":          "declare a check block in the table",
}

// diagnosticHint returns advice for a diagnostic caused by a common mistake, or "".
func diagnosticHint(d *hcl.Diagnostic) string {
	switch d.Summary {
	case "Unknown variable":
		m := unknownVariableRe.FindStringSubmatch(d.Detail)
		if m == nil {
			return ""
		}
		name := m[1]
		if name == "enum" {
			return `quote enum references: type = "enum.name"`
		}
		hint := fmt.Sprintf(`only type keywords such as integer, text or varchar can be written without quotes. `+
			`Quote other values ("%s"), or use native("%s") for a type specific to your database`, name, name)
		if s := closestType(name); s != "" && !strings.Contains(d.Detail, "Did you mean") {
			hint = fmt.Sprintf("did you mean the type %s? ", s) + hint
		}
		return hint
	case "Call to unknown function":
		m := unknownFunctionRe.FindStringSubmatch(d.Detail)
		if m == nil {
			return ""
		}
		if IsValidType(m[1]) {
			return fmt.Sprintf(`quote a type with parameters: type = "%s(...)"`, m[1])
		}
		return "the functions available are env(), native() and now()"
	case "Unsupported argument":
		if m := unsupportedArgRe.FindStringSubmatch(d.Detail); m != nil {
			return argumentHints[strings.ToLower(m[1])]
		}
	case "Invalid character":
		if strings.Contains(d.Detail, "Single quotes are not valid") {
			return `SQL in an attribute goes inside double quotes, e.g. default = "'active'" for the string 'active'`
		}
	case "Error in function call":
		if m := envNotSetRe.FindStringSubmatch(d.Detail); m != nil {
			return fmt.Sprintf("set %s in the environment before running cadabra, e.g. export %s=...", m[1], m[1])
		}
	}
	return ""
}

// closestType returns the type keyword closest to name, if one is near enough to be a
// likely typo.
func closestType(name string) string {
	name = strings.ToLower(name)
	keywords := make([]string, 0, len(validGenericTypes))
	for k := range validGenericTypes {
		keywords = append(keywords, k)
	}
	sort.Strings(keywords)
	best, bestDist := "", 3
	for _, k := range keywords {
		if d := editDistance(name, k); d < bestDist {
			best, bestDist = k, d
		}
	}
	if best == name {
		return ""
	}
	return best
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
