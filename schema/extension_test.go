package schema

import (
	"strings"
	"testing"
)

func TestDiff_Extensions(t *testing.T) {
	current := &Schema{Extensions: []*Extension{
		{Name: "cube", SchemaName: "public", Version: "1.5"},
		{Name: "earthdistance", SchemaName: "public", Version: "1.2", Requires: []string{"cube"}},
		{Name: "hstore", SchemaName: "public", Version: "1.7"},
		{Name: "citext", SchemaName: "public", Version: "1.6"},
	}}
	if ops := Diff(&Schema{}, current); len(ops) != 0 {
		t.Errorf("files without extensions manage none: %+v", ops)
	}
	desired := &Schema{Extensions: []*Extension{
		{Name: "hstore", Version: "1.8"},
		{Name: "citext"}, // no version or schema: matches any
		{Name: "pgcrypto", SchemaName: "ext"},
	}}
	var got []string
	for _, op := range Diff(desired, current) {
		s := op.Type.String()
		if op.Extension != nil {
			s += " " + op.Extension.Name
		}
		got = append(got, s)
	}
	want := "CreateSchema, AlterExtension hstore, CreateExtension pgcrypto, DropExtension earthdistance, DropExtension cube"
	if strings.Join(got, ", ") != want {
		t.Errorf("ops = %s\nwant  %s", strings.Join(got, ", "), want)
	}
}

func TestValidate_Extensions(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "postgres"}, Extensions: []*Extension{
		{Name: "pgcrypto", Source: "e:1"}, {Name: "pgcrypto", Source: "e:2"}}}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), `e:2: extension "pgcrypto" is declared more than once (also at e:1)`) {
		t.Errorf("err = %v", err)
	}
	s.Database.Type = "mysql"
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "MySQL has no extensions") {
		t.Errorf("err = %v", err)
	}
}
