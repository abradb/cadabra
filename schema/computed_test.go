package schema

import (
	"strings"
	"testing"
)

func computedTable(total *Column, dbType string) *Table {
	// The check names the column quoted, as each database quotes names: on MySQL "total"
	// would be a string.
	quoted := `"total"`
	if dbType == "mysql" {
		quoted = "`total`"
	}
	return &Table{
		Name: "items", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*Column{
			{Name: "id", Type: ColumnType{Generic: "integer"}, PrimaryKey: true, NotNull: true},
			{Name: "price", Type: ColumnType{Generic: "integer"}},
			total,
		},
		Indexes: []*Index{{Name: "idx_total", Columns: []string{"total"}}, {Name: "idx_price", Columns: []string{"price"}}},
		Checks:  []*Check{{Name: "total_ok", Expr: quoted + " > 0"}, {Name: "price_ok", Expr: "price > 0"}},
	}
}

func computed(expr string, stored bool) *Column {
	return &Column{Name: "total", Type: ColumnType{Generic: "integer"}, Computed: &expr, Stored: stored}
}

func opNames(ops []Operation) string {
	var out []string
	for _, op := range ops {
		name := op.Type.String()
		switch {
		case op.Index != nil:
			name += ":" + op.Index.Name
		case op.Check != nil:
			name += ":" + op.Check.Name
		case op.Rebuild:
			name += ":rebuild"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestDiff_ComputedColumnChanges(t *testing.T) {
	plain := &Column{Name: "total", Type: ColumnType{Generic: "integer"}}
	const rebuild = "DropCheck:total_ok DropIndex:idx_total DropColumn:rebuild AddColumn:rebuild AddIndex:idx_total AddCheck:total_ok"
	for _, tc := range []struct {
		name, db string
		from, to *Column
		want     string
	}{
		{"same expression written differently", "postgres", computed("(price * 2)", true), computed("price*2", true), ""},
		{"new expression on PostgreSQL", "postgres", computed("price * 2", true), computed("price * 3", true), rebuild},
		{"new expression on MySQL", "mysql", computed("price * 2", true), computed("price * 3", true), "AlterColumn"},
		{"plain to computed on PostgreSQL", "postgres", plain, computed("price * 2", true), rebuild},
		{"computed to plain on PostgreSQL", "postgres", computed("price * 2", true), plain, "AlterColumn"},
		{"plain to stored on MySQL", "mysql", plain, computed("price * 2", true), "AlterColumn"},
		{"stored to plain on MySQL", "mysql", computed("price * 2", true), plain, "AlterColumn"},
		{"virtual to stored on MySQL", "mysql", computed("price * 2", false), computed("price * 2", true), rebuild},
		{"plain to virtual on MySQL", "mysql", plain, computed("price * 2", false), rebuild},
		{"virtual to plain on MySQL", "mysql", computed("price * 2", false), plain, rebuild},
	} {
		desired := &Schema{Database: DatabaseConfig{Type: tc.db}, Tables: []*Table{computedTable(tc.to, tc.db)}}
		current := &Schema{Tables: []*Table{computedTable(tc.from, tc.db)}}
		if got := opNames(Diff(desired, current)); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// A unique computed column that another table's foreign key references: the key is
// dropped before the column and added back after it.
func TestDiff_RebuiltColumnReleasesForeignKeys(t *testing.T) {
	ref := func(total *Column) []*Table {
		total.Unique = true
		return []*Table{computedTable(total, "postgres"), {Name: "lines", SchemaName: "public",
			Columns:     []*Column{{Name: "total", Type: ColumnType{Generic: "integer"}}},
			ForeignKeys: []*ForeignKey{{Name: "fk_total", Columns: []string{"total"}, References: "items", RefColumns: []string{"total"}}}}}
	}
	ops := Diff(&Schema{Tables: ref(computed("price * 3", true))}, &Schema{Tables: ref(computed("price * 2", true))})
	got := opNames(ops)
	drop, column := strings.Index(got, "DropForeignKey"), strings.Index(got, "DropColumn")
	if drop < 0 || drop > column || !strings.HasSuffix(got, "AddForeignKey") {
		t.Errorf("got %s", got)
	}
}

func TestValidate_ComputedColumns(t *testing.T) {
	expr, empty := "price * 2", " "
	s := &Schema{Database: DatabaseConfig{Type: "postgres"}, Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{
		{Name: "ok", Type: ColumnType{Generic: "integer"}, Computed: &expr, Stored: true},
		{Name: "virtual", Type: ColumnType{Generic: "integer"}, Computed: &expr},
		{Name: "stored_only", Type: ColumnType{Generic: "integer"}, Stored: true},
		{Name: "empty", Type: ColumnType{Generic: "integer"}, Computed: &empty, Stored: true},
		{Name: "with_default", Type: ColumnType{Generic: "integer"}, Computed: &expr, Stored: true, Default: str("1")},
		{Name: "identity", Type: ColumnType{Generic: "integer"}, Computed: &expr, Stored: true, Generated: str("always")},
		{Name: "serial", Type: ColumnType{Generic: "serial"}, Computed: &expr, Stored: true},
	}}}}
	requireProblems(t, validationErrors(t, s),
		`column "virtual": computed columns on PostgreSQL must set stored = true`,
		`column "stored_only": stored applies only to computed columns`,
		`column "empty": computed is empty`,
		`column "with_default": a computed column can't also have a default`,
		`column "identity": a computed column can't also be an identity column`,
		`column "serial": a computed column can't be serial`)

	// MySQL has virtual computed columns.
	s.Database.Type = "mysql"
	s.Tables[0].Columns = s.Tables[0].Columns[:2]
	requireProblems(t, validationErrors(t, s))
}

func TestValidate_MySQLForeignKeyOnVirtualColumn(t *testing.T) {
	expr := "id + 1"
	s := &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: []*Table{
		{Name: "p", SchemaName: "public", PrimaryKey: []string{"id"}, Columns: []*Column{
			{Name: "id", Type: ColumnType{Generic: "integer"}, PrimaryKey: true},
			{Name: "v", Type: ColumnType{Generic: "integer"}, Computed: &expr, Unique: true},
		}},
		{Name: "c", SchemaName: "public", Columns: []*Column{
			{Name: "pv", Type: ColumnType{Generic: "integer"}},
			{Name: "x", Type: ColumnType{Generic: "integer"}, Computed: &expr},
		}, ForeignKeys: []*ForeignKey{
			{Name: "fk_v", Columns: []string{"pv"}, References: "p", RefColumns: []string{"v"}},
			{Name: "fk_x", Columns: []string{"x"}, References: "p", RefColumns: []string{"id"}},
		}},
	}}
	requireProblems(t, validationErrors(t, s),
		`foreign key "fk_v": ref_columns has "v", a virtual computed column, which MySQL doesn't allow`,
		`foreign key "fk_x": columns has "x", a virtual computed column`)
}
