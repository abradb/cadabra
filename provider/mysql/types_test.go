package mysql

import (
	"strconv"
	"testing"
)

func TestReverseMapType(t *testing.T) {
	cases := map[string]string{
		// Types with a generic equivalent stay generic.
		"int":           "integer",
		"bigint":        "bigint",
		"tinyint(1)":    "boolean",
		"varchar(255)":  "varchar(255)",
		"char(36)":      "char(36)",
		"decimal(10,2)": "numeric(10,2)",
		"timestamp":     "timestamp",
		"json":          "json",
		// Everything else is native, verbatim, keeping unsigned and display widths.
		"int unsigned":           `native("int unsigned")`,
		"bigint unsigned":        `native("bigint unsigned")`,
		"tinyint":                `native("tinyint")`,
		"int(11)":                `native("int(11)")`,
		"datetime":               `native("datetime")`,
		"datetime(3)":            `native("datetime(3)")`,
		"timestamp(6)":           `native("timestamp(6)")`,
		"enum('a','b')":          `native("enum('a','b')")`,
		"mediumtext":             `native("mediumtext")`,
		"decimal(10,2) unsigned": `native("decimal(10,2) unsigned")`,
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
