package mysql

import (
	"testing"

	"github.com/abradb/cadabra/schema"
)

var testReserved = map[string]bool{"ORDER": true, "KEY": true, "CHECK": true}

func TestCleanCheckClause(t *testing.T) {
	tests := []struct {
		name, clause, want string
	}{
		{"plain names lose backticks", "(`age` > 0)", "(age > 0)"},
		{"reserved word keeps backticks", "(`order` > 0)", "(`order` > 0)"},
		{"reserved word in any case", "(`Key` <> 0)", "(`Key` <> 0)"},
		{"name with a space keeps backticks", "((`my col` > 1) and (`a``b` < 5))", "((`my col` > 1) and (`a``b` < 5))"},
		{"charset introducer", "(`status` in (_utf8mb4\\'a\\',_utf8mb4\\'b\\'))", "(status in ('a','b'))"},
		{"underscore inside a literal is kept", "(`code` <> _utf8mb4\\'foo_bar\\')", "(code <> 'foo_bar')"},
		{"quote inside a literal", "(`note` <> _latin1\\'it\\\\\\'s `x`\\')", "(note <> 'it''s `x`')"},
		{"backslash inside a literal", "(`note` <> _latin1\\'back\\\\\\\\slash\\')", "(note <> 'back\\\\slash')"},
		{"underscore names are not introducers", "(`_x` > _y)", "(_x > _y)"},
	}
	for _, tt := range tests {
		if got := cleanCheckClause(tt.clause, testReserved); got != tt.want {
			t.Errorf("%s: cleanCheckClause(%q) = %q, want %q", tt.name, tt.clause, got, tt.want)
		}
	}
}

func TestCleanCheckClause_UnknownReservedWordsKeepBackticks(t *testing.T) {
	if got := cleanCheckClause("(`age` > 0)", nil); got != "(`age` > 0)" {
		t.Errorf("got %q", got)
	}
}

// The cleaned clause compares equal to what the user declared.
func TestCleanCheckClause_MatchesDeclared(t *testing.T) {
	tests := []struct{ declared, clause string }{
		{"`order` > 0", "(`order` > 0)"},
		{"note <> 'it''s `x`'", "(`note` <> _latin1\\'it\\\\\\'s `x`\\')"},
		{"code <> 'foo_bar'", "(`code` <> _utf8mb4\\'foo_bar\\')"},
		{"`age` > 0", "(`age` > 0)"},
	}
	for _, tt := range tests {
		got := schema.NormalizeCheckExpr(cleanCheckClause(tt.clause, testReserved))
		if !schema.ExprEqual(tt.declared, got) {
			t.Errorf("declared %q does not match introspected %q", tt.declared, got)
		}
	}
}
