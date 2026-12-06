package schema

import (
	"testing"
)

func TestNormalizeCheckExpr(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"age > 0", "age > 0"},
		{"(age > 0)", "age > 0"},
		{"CHECK ((age > 0))", "age > 0"},                       // pg_get_constraintdef
		{"CHECK ((total >= (0)::numeric))", "total >= 0"},      // PostgreSQL casts literals
		{"CHECK (((email)::text <> ''::text))", "email <> ''"}, // ...and columns
		{"((status)::text = 'a'::character varying)", "status = 'a'"},
		// Parentheses around comparisons combined with AND, OR and NOT don't matter...
		{"(age > 0) AND (age < 200)", "age > 0 AND age < 200"},
		{"CHECK (((age > 0) AND (age < 200)))", "age > 0 AND age < 200"},
		{"((status)::text <> 'archived'::text) AND (deleted_at IS NULL)", "status <> 'archived' AND deleted_at IS NULL"},
		{"NOT (a IS NULL) or (b = 'x (y) and z')", "NOT a IS NULL or b = 'x (y) and z'"},
		// ...but around AND or OR inside another AND or OR, arithmetic and function
		// arguments they do.
		{"((a > 0) OR (b > 0)) AND (c > 0)", "(a > 0 OR b > 0) AND c > 0"},
		{"(a + b) * c > 0", "(a + b) * c > 0"},
		{"lower(email) = email", "lower(email) = email"},
		{"(a > 0) = (b > 0)", "(a > 0) = (b > 0)"},
		{"  age   >  0 ", "age > 0"},
	}
	for _, c := range cases {
		if got := NormalizeCheckExpr(c.in); got != c.want {
			t.Errorf("NormalizeCheckExpr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeDefault(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"'active'::user_status", "'active'"},
		{"'x'::character varying", "'x'"},
		{"now()", "now()"},
		{"CURRENT_TIMESTAMP", "now()"},
		{"current_timestamp()", "now()"},
		{"false", "false"},
		{"0", "0"},
	}
	for _, c := range cases {
		if got := NormalizeDefault(c.in); got != c.want {
			t.Errorf("NormalizeDefault(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDiff_EquivalentCheckAndDefaultAreNoChange(t *testing.T) {
	active := "'active'"
	activeCast := "'active'::user_status"
	desired := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "text"}, Default: &active}},
		Checks:  []*Check{{Name: "status_set", Expr: "status <> ''"}},
	}}}
	current := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "text"}, Default: &activeCast}},
		Checks:  []*Check{{Name: "status_set", Expr: "CHECK ((status <> ''::text))"}},
	}}}

	if ops := Diff(desired, current); len(ops) != 0 {
		t.Errorf("expected no operations, got %d: %+v", len(ops), ops)
	}
}

func TestDiff_CreatesTablesInDeclaredOrder(t *testing.T) {
	desired := &Schema{}
	names := []string{"users", "posts", "comments", "tags", "likes", "follows"}
	for _, n := range names {
		desired.Tables = append(desired.Tables, &Table{Name: n, SchemaName: "public"})
	}

	// Map iteration used to make this order random from run to run.
	for run := 0; run < 20; run++ {
		ops := Diff(desired, &Schema{})
		for i, op := range ops {
			if op.Table != names[i] {
				t.Fatalf("run %d: op %d is %q, want %q", run, i, op.Table, names[i])
			}
		}
	}
}

func TestExprEqual(t *testing.T) {
	if !ExprEqual("age > 0 AND email IS NOT NULL", "((age > 0) and (email is not null))") {
		t.Error("keyword case should not matter")
	}
	if ExprEqual("status = 'A'", "status = 'a'") {
		t.Error("case inside string literals matters")
	}
}
