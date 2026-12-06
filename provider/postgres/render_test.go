package postgres

import (
	"strings"
	"testing"
)

func TestCheckExpression(t *testing.T) {
	safe := []string{
		"a > 0",
		"(a > 0) AND (b IS NULL)",
		"status IN ('open', 'closed')",
		"note <> ')'",                        // a parenthesis in a literal
		"note <> 'it''s ) -- not a comment'", // doubled quotes, comment marker in a literal
		`"weird ) col" > 0`,                  // a parenthesis in a quoted identifier
		`"a "" ) b" > 0`,                     // doubled quote in an identifier
		`note <> E'it\'s )'`,                 // backslash escape in an E string
		`note ~ '^\d+$'`,                     // backslashes in a plain literal are not escapes
		"lower(email) = email",
		"a - -1 > 0",
	}
	for _, expr := range safe {
		if err := checkExpression(expr); err != nil {
			t.Errorf("checkExpression(%q) = %v, want nil", expr, err)
		}
	}

	unsafe := map[string]string{
		"a > 0), ADD COLUMN secret text, INHERIT public.other, ADD CONSTRAINT zz CHECK (true": "didn't open",
		"a > 0), ADD CONSTRAINT zz2 CHECK (pg_sleep(3) IS NULL":                               "didn't open",
		"(a > 0":                "don't balance",
		"a > 0; DROP TABLE t":   ";",
		"a > 0 -- comment":      "comment",
		"a > 0 /* comment */":   "comment",
		"note <> 'unterminated": "unterminated",
		`"unterminated > 0`:     "unterminated",
		"note <> $$x$$":         "$",
		// Not an E string, so \ is no escape: the literal ends at \' and ) breaks out.
		`note <> 'x\'), ADD COLUMN y int, ADD CONSTRAINT z CHECK (a > 0`: "didn't open",
		`note <> E'x\') , ADD (y'`:                                       "", // the escaped quote keeps ) inside the literal
		"a > 0)":                                                         "didn't open",
	}
	for expr, want := range unsafe {
		err := checkExpression(expr)
		if want == "" {
			if err != nil {
				t.Errorf("checkExpression(%q) = %v, want nil", expr, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("checkExpression(%q) = %v, want an error mentioning %q", expr, err, want)
		}
	}
}
