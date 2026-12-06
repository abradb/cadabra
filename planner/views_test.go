package planner

import (
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

type fakeViews struct {
	blocks bool
	views  map[string][]string // by table + "." + column
	asked  []string
}

func (f *fakeViews) ColumnViews(schemaName, table, column string) ([]string, error) {
	f.asked = append(f.asked, schemaName+"."+table+"."+column)
	if column == "broken" {
		return nil, errors.New("no access")
	}
	return f.views[table+"."+column], nil
}

func (f *fakeViews) TableViews(schemaName, table string) ([]string, error) {
	f.asked = append(f.asked, schemaName+"."+table)
	return f.views[table], nil
}

func (f *fakeViews) ViewsBlockColumnChanges() bool { return f.blocks }

// Only dropped, rebuilt and (where views block it) retyped columns are looked up.
func TestCheckViews(t *testing.T) {
	text, num := schema.ColumnType{Generic: "text"}, schema.ColumnType{Generic: "integer"}
	ops := []schema.Operation{
		{Type: schema.OpDropColumn, Table: "t", Column: &schema.Column{Name: "a"}, Rebuild: true},
		{Type: schema.OpDropColumn, Table: "t", Column: &schema.Column{Name: "b"}},
		{Type: schema.OpAlterColumn, Table: "t", OldColumn: &schema.Column{Name: "c", Type: text}, NewColumn: &schema.Column{Name: "c", Type: num}},
		{Type: schema.OpAlterColumn, Table: "t", OldColumn: &schema.Column{Name: "d", Type: text}, NewColumn: &schema.Column{Name: "d", Type: text, NotNull: true}},
		{Type: schema.OpDropColumn, Table: "t", SchemaName: "app", Column: &schema.Column{Name: "broken"}},
	}
	views := map[string][]string{"t.a": {"v1", "other.v2"}, "t.b": {"v3"}, "t.c": {"v4"}, "t.d": {"v5"}}

	r := &fakeViews{blocks: true, views: views}
	_, err := checkViews(ops, r, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{`column "a" of table "t" is dropped and added back`, `views "v1", "other.v2" use it`,
		`column "b" of table "t" is dropped, and view "v3" uses it`, `column "c" of table "t" changes type, and view "v4" uses it`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if strings.Join(r.asked, " ") != "public.t.a public.t.b public.t.c app.t.broken" {
		t.Errorf("asked about %v", r.asked)
	}

	r = &fakeViews{views: views}
	warnings, err := checkViews(ops, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 3 || !strings.Contains(warnings[0], "reading them works again once the column is added back") ||
		!strings.Contains(warnings[1], "reading it fails afterwards") || !strings.Contains(warnings[2], "could not check which views") {
		t.Errorf("warnings = %q", warnings)
	}
}

// A dropped table is looked up as a whole.
func TestCheckViews_DropTable(t *testing.T) {
	ops := []schema.Operation{{Type: schema.OpDropTable, Table: "old"}, {Type: schema.OpDropTable, Table: "unused"}}
	views := map[string][]string{"old": {"v1"}}
	if _, err := checkViews(ops, &fakeViews{blocks: true, views: views}, nil); err == nil ||
		!strings.Contains(err.Error(), `table "old" is dropped, and view "v1" uses it`) {
		t.Errorf("err = %v", err)
	}
	warnings, err := checkViews(ops, &fakeViews{views: views}, nil)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "reading it fails afterwards") {
		t.Errorf("warnings = %q, %v", warnings, err)
	}
}
