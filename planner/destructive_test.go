package planner

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func nt(native string) schema.ColumnType {
	return schema.ColumnType{Native: &native}
}

func ct(generic string, params ...string) schema.ColumnType {
	return schema.ColumnType{Generic: generic, Parameters: params}
}

func TestTypeChangeKeepsData(t *testing.T) {
	native := "int unsigned"
	tests := []struct {
		from, to schema.ColumnType
		keeps    bool
	}{
		{ct("integer"), ct("bigint"), true},
		{ct("smallint"), ct("int"), true},
		{ct("bigint"), ct("integer"), false},
		{ct("integer"), ct("smallint"), false},
		{ct("integer"), ct("numeric"), true},
		{ct("integer"), ct("numeric", "5"), false},
		{ct("float"), ct("double"), true},
		{ct("double"), ct("float"), false},
		{ct("varchar", "50"), ct("varchar", "255"), true},
		{ct("varchar", "255"), ct("varchar", "50"), false},
		{ct("varchar", "255"), ct("varchar"), true},
		{ct("varchar"), ct("varchar", "255"), false},
		{ct("varchar", "255"), ct("text"), true},
		{ct("text"), ct("varchar", "255"), false},
		{ct("enum.status"), ct("text"), true},
		{ct("text"), ct("enum.status"), false},
		{ct("numeric", "10", "2"), ct("numeric", "12", "2"), true},
		{ct("numeric", "10", "2"), ct("numeric", "12", "4"), true},
		{ct("numeric", "10", "2"), ct("numeric", "10", "4"), false},
		{ct("numeric", "10", "2"), ct("numeric", "10", "0"), false},
		{ct("numeric", "10", "2"), ct("decimal"), true},
		{ct("numeric"), ct("numeric", "10", "2"), false},
		{ct("text"), ct("integer"), false},
		{ct("timestamp"), ct("date"), false},
		{ct("integer"), schema.ColumnType{Native: &native}, false},
		{nt("enum('a','b')"), nt("enum('a','b','c')"), true},
		{nt("enum('a','b')"), nt("enum('b','a')"), true},
		{nt("enum('a','b')"), nt("enum('a')"), false},
		{nt("int unsigned"), nt("bigint unsigned"), false},
	}
	for _, tt := range tests {
		if got := typeChangeKeepsData(tt.from, tt.to, "postgres"); got != tt.keeps {
			t.Errorf("%s -> %s: keeps data = %v, want %v", tt.from.String(), tt.to.String(), got, tt.keeps)
		}
	}
}

func destructivePlanOps() []schema.Operation {
	return []schema.Operation{
		{Type: schema.OpDropTable, Table: "old", SchemaName: "public"},
		{Type: schema.OpDropColumn, Table: "users", SchemaName: "app", Column: &schema.Column{Name: "draft"}},
		{Type: schema.OpAlterColumn, Table: "users", SchemaName: "public",
			OldColumn: &schema.Column{Name: "email", Type: ct("varchar", "255")},
			NewColumn: &schema.Column{Name: "email", Type: ct("varchar", "50")}},
		// Keeps its data: not listed.
		{Type: schema.OpAlterColumn, Table: "users", SchemaName: "public",
			OldColumn: &schema.Column{Name: "age", Type: ct("integer")},
			NewColumn: &schema.Column{Name: "age", Type: ct("bigint")}},
		{Type: schema.OpDropIndex, Table: "users", SchemaName: "public", Index: &schema.Index{Name: "idx"}},
		{Type: schema.OpAlterColumn, Table: "users", SchemaName: "public",
			OldColumn: &schema.Column{Name: "bio", Type: ct("text")},
			NewColumn: &schema.Column{Name: "bio", Type: ct("text"), NotNull: true}},
	}
}

func TestDestructiveChanges(t *testing.T) {
	got := destructiveChanges(destructivePlanOps(), "")
	want := []string{
		`drops table "old" and all its rows`,
		`drops column "draft" of table "app"."users" and its data`,
		`changes column "email" of table "users" from varchar(255) to varchar(50), which can truncate, round or reject existing values`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFormatPlan_FlagsDestructiveChanges(t *testing.T) {
	ops := destructivePlanOps()
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Destructive: destructiveChanges(ops, "")}
	var out bytes.Buffer
	FormatPlan(plan, &out)
	for _, want := range []string{
		`- table "old" will be destroyed, with all its rows`,
		`- column "draft" will be removed, with its data`,
		"the type change can lose data",
		"Warning: this plan deletes data or can lose it:\n  - drops table \"old\" and all its rows",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("plan output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Count(out.String(), "the type change can lose data") != 1 {
		t.Errorf("only the varchar change can lose data:\n%s", out.String())
	}

	warnings := ApplyWarnings(plan)
	if len(warnings) == 0 || !strings.Contains(warnings[0], "deletes data or can lose it (3 changes listed above)") {
		t.Errorf("apply warnings = %q", warnings)
	}
}

func TestFormatPlan_NoDestructiveWarning(t *testing.T) {
	ops := []schema.Operation{{Type: schema.OpAddColumn, Table: "users", Column: &schema.Column{Name: "x", Type: ct("text")}}}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Destructive: destructiveChanges(ops, ""), Transactional: true}
	var out bytes.Buffer
	FormatPlan(plan, &out)
	if strings.Contains(out.String(), "Warning") || len(ApplyWarnings(plan)) != 0 {
		t.Errorf("unexpected warning:\n%s\n%q", out.String(), ApplyWarnings(plan))
	}
}

func TestTypeChangeKeepsData_Widenings(t *testing.T) {
	tests := []struct {
		from, to schema.ColumnType
		db       string
		keeps    bool
	}{
		{ct("text"), ct("varchar"), "postgres", true},
		{ct("text"), ct("varchar", "255"), "postgres", false},
		{ct("integer"), ct("numeric", "10"), "postgres", true},
		{ct("integer"), ct("numeric", "12", "2"), "postgres", true},
		{ct("integer"), ct("numeric", "11", "2"), "postgres", false},
		{ct("smallint"), ct("numeric", "5"), "postgres", true},
		{ct("bigint"), ct("numeric", "19"), "postgres", true},
		{ct("bigint"), ct("numeric", "18"), "postgres", false},
		{ct("integer"), ct("double"), "postgres", true},
		{ct("smallint"), ct("double"), "postgres", true},
		{ct("bigint"), ct("double"), "postgres", false},
		{ct("smallint"), ct("float"), "postgres", true},
		{ct("integer"), ct("float"), "postgres", false},
		{ct("json"), ct("jsonb"), "postgres", false},
		// PostgreSQL's default fractional precision is 6, the most it has.
		{nt("timestamp(3)"), ct("timestamp"), "postgres", true},
		{ct("timestamp"), nt("timestamp(3)"), "postgres", false},
		{nt("timestamp(3)"), nt("timestamp(6)"), "postgres", true},
		{nt("timestamp(6)"), nt("timestamp(3)"), "postgres", false},
		{nt("timestamp(3) without time zone"), ct("timestamp"), "postgres", true},
		{nt("timestamptz(3)"), nt("timestamp(6) with time zone"), "postgres", true},
		{nt("timestamp(3)"), ct("timestamptz"), "postgres", false},
		{nt("time(2)"), ct("time"), "postgres", true},
		// MySQL's default is 0.
		{nt("timestamp(3)"), ct("timestamp"), "mysql", false},
		{ct("timestamp"), nt("timestamp(3)"), "mysql", true},
		{nt("datetime(3)"), nt("datetime(6)"), "mysql", true},
		// Unknown database: assume the worst.
		{ct("timestamp"), nt("timestamp(6)"), "", true},
		{nt("timestamp(6)"), ct("timestamp"), "", false},
	}
	for _, tt := range tests {
		if got := typeChangeKeepsData(tt.from, tt.to, tt.db); got != tt.keeps {
			t.Errorf("%s -> %s on %q: keeps data = %v, want %v", tt.from.String(), tt.to.String(), tt.db, got, tt.keeps)
		}
	}
}

func TestDestructiveChange_Charset(t *testing.T) {
	op := func(old, new *schema.Column) schema.Operation {
		return schema.Operation{Type: schema.OpAlterColumn, Table: "t", OldColumn: old, NewColumn: new}
	}
	text := schema.ColumnType{Generic: "text"}
	latin1 := &schema.Column{Name: "c", Type: text, IntrospectedCollation: "latin1_swedish_ci"}
	if d := destructiveChange(op(latin1, &schema.Column{Name: "c", Type: text, Charset: "utf8mb4"}), "mysql"); !strings.Contains(d, "from latin1 to utf8mb4") {
		t.Errorf("to another character set: %q", d)
	}
	if d := destructiveChange(op(latin1, &schema.Column{Name: "c", Type: text}), "mysql"); d != "" {
		t.Errorf("no declared character set leaves it alone: %q", d)
	}
	if d := destructiveChange(op(latin1, &schema.Column{Name: "c", Type: text, Collation: "latin1_bin"}), "mysql"); !strings.Contains(d,
		`changes the collation of column "c" of table "t" from latin1_swedish_ci to latin1_bin`) {
		t.Errorf("a collation of the same character set: %q", d)
	}
	if d := destructiveChange(op(latin1, &schema.Column{Name: "c", Type: text, Charset: "latin1"}), "mysql"); d != "" {
		t.Errorf("the same character set: %q", d)
	}
}

func TestDestructiveChange_RemovesOnUpdate(t *testing.T) {
	onUpdate, none := "CURRENT_TIMESTAMP", "none"
	op := schema.Operation{Type: schema.OpAlterColumn, Table: "t",
		OldColumn: &schema.Column{Name: "at", OnUpdate: &onUpdate}, NewColumn: &schema.Column{Name: "at", OnUpdate: &none}}
	if d := destructiveChange(op, "mysql"); !strings.Contains(d, `removes ON UPDATE CURRENT_TIMESTAMP from column "at"`) {
		t.Errorf("got %q", d)
	}
}

func TestDestructiveChange_ComputedBecomesPlain(t *testing.T) {
	expr := "a * 2"
	computed := &schema.Column{Name: "v", Computed: &expr}
	plain := &schema.Column{Name: "v"}
	inPlace := schema.Operation{Type: schema.OpAlterColumn, Table: "t", OldColumn: computed, NewColumn: plain}
	if d := destructiveChange(inPlace, "postgres"); !strings.Contains(d, `makes column "v" of table "t" stop being computed: it keeps its current values`) {
		t.Errorf("in place: %q", d)
	}
	rebuilt := schema.Operation{Type: schema.OpDropColumn, Table: "t", Column: computed, NewColumn: plain, Rebuild: true}
	if d := destructiveChange(rebuilt, "mysql"); !strings.Contains(d, "adds it back as an empty plain column") {
		t.Errorf("re-created: %q", d)
	}
	if got := computedWarnings([]schema.Operation{inPlace}, schema.DialectStandard); len(got) != 1 || !strings.Contains(got[0], "run cadabra inspect again") {
		t.Errorf("warnings = %q", got)
	}
}
