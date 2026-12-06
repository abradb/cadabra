package schema

import "testing"

func TestColumnTypeEqual(t *testing.T) {
	native := func(s string) ColumnType { return ColumnType{Native: &s} }
	generic := func(name string, params ...string) ColumnType { return ColumnType{Generic: name, Parameters: params} }

	equal := []struct{ a, b ColumnType }{
		{generic("int"), generic("integer")},
		{generic("numeric", "10"), generic("numeric", "10", "0")},
		{generic("char"), generic("char", "1")},
		{native("GEOMETRY(Point, 4326)"), native("geometry(Point,4326)")},
		{native("INTEGER []"), native("integer[]")},
		{native("jsonb"), generic("jsonb")},
		{native("varchar(10)"), generic("varchar", "10")},
	}
	for _, c := range equal {
		if !c.a.Equal(c.b) || !c.b.Equal(c.a) {
			t.Errorf("%s should equal %s", c.a, c.b)
		}
	}

	different := []struct{ a, b ColumnType }{
		{generic("numeric", "10", "2"), generic("numeric", "10")},
		{generic("char", "2"), generic("char")},
		{native("integer[]"), generic("integer")},
		{native("int unsigned"), native("int")},
	}
	for _, c := range different {
		if c.a.Equal(c.b) || c.b.Equal(c.a) {
			t.Errorf("%s should not equal %s", c.a, c.b)
		}
	}
}
