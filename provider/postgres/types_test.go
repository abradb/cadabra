package postgres

import (
	"strconv"
	"testing"
)

func TestReverseMapType(t *testing.T) {
	cases := map[string]string{
		// Types with a generic equivalent stay generic.
		"integer":                        "integer",
		"bigint":                         "bigint",
		"boolean":                        "boolean",
		"real":                           "float",
		"double precision":               "double",
		"character varying(255)":         "varchar(255)",
		"character varying":              "varchar",
		"character(2)":                   "char(2)",
		"numeric(10,2)":                  "numeric(10,2)",
		"numeric":                        "numeric",
		"timestamp without time zone":    "timestamp",
		"timestamp(3) without time zone": "timestamp(3)",
		"timestamp with time zone":       "timestamptz",
		"timestamp(3) with time zone":    "timestamptz(3)",
		"time without time zone":         "time",
		"uuid":                           "uuid",
		"jsonb":                          "jsonb",
		"bytea":                          "bytea",
		// Everything else is native, verbatim.
		"integer[]":               `native("integer[]")`,
		"character varying(20)[]": `native("character varying(20)[]")`,
		"interval":                `native("interval")`,
		"inet":                    `native("inet")`,
		"time with time zone":     `native("time with time zone")`,
		"bit(8)":                  `native("bit(8)")`,
		"geometry(Point,4326)":    `native("geometry(Point,4326)")`,
		`"MyType"`:                `native("\"MyType\"")`,
		"other.status":            `native("other.status")`,
	}
	for in, want := range cases {
		ct := ReverseMapType(in)
		got := ct.String()
		if ct.Native != nil {
			got = "native(" + strconv.Quote(*ct.Native) + ")"
		}
		if got != want {
			t.Errorf("ReverseMapType(%q) = %s, want %s", in, got, want)
		}
	}
}
