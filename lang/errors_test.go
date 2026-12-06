package lang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseErrors_LocationAndHint(t *testing.T) {
	column := func(attrs string) string {
		return "table \"t\" {\n  column \"a\" {\n" + attrs + "\n  }\n}\n"
	}
	tests := []struct {
		name, src string
		want      []string
	}{
		{"misspelled type keyword", column("    type = varchr"),
			[]string{"schema.cadabra:3,12: Unknown variable", `Hint: only type keywords`, `native("varchr")`}},
		{"unquoted type with parameters", column("    type = varchar(255)"),
			[]string{"schema.cadabra:3,12: Call to unknown function", `Hint: quote a type with parameters: type = "varchar(...)"`}},
		{"unquoted enum reference", column("    type = enum.status"),
			[]string{"schema.cadabra:3,12", `Hint: quote enum references: type = "enum.name"`}},
		{"nullable", column("    type = text\n    nullable = true"),
			[]string{"schema.cadabra:4,5: Unsupported argument", "Hint: columns allow NULL unless they set not_null = true"}},
		{"single-quoted default", column("    type = text\n    default = 'x'"),
			[]string{"schema.cadabra:4,15: Invalid character", `Hint: SQL in an attribute goes inside double quotes`}},
		{"unknown quoted type", column(`    type = "varchr(20)"`),
			[]string{`schema.cadabra:2: table "t": column "a": type: unknown type: "varchr"`, "Hint: did you mean varchar?"}},
		{"database type", column(`    type = "geometry"`),
			[]string{`schema.cadabra:2: table "t"`, `Hint: use native("geometry")`}},
		{"unset environment variable", "db \"postgres\" {\n  password = env(\"CADABRA_TEST_UNSET_VAR\")\n}\n",
			[]string{"schema.cadabra:2,14", "Hint: set CADABRA_TEST_UNSET_VAR in the environment"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "schema.cadabra"), []byte(tt.src), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := ParseDir(dir)
			if err == nil {
				t.Fatal("expected an error")
			}
			msg := strings.ReplaceAll(err.Error(), dir+string(filepath.Separator), "")
			for _, want := range tt.want {
				if !strings.Contains(msg, want) {
					t.Errorf("error lacks %q:\n%s", want, msg)
				}
			}
			if strings.Count(msg, "Hint:") != 1 {
				t.Errorf("want exactly one hint:\n%s", msg)
			}
		})
	}
}

func TestClosestType(t *testing.T) {
	for in, want := range map[string]string{"varchr": "varchar", "integr": "integer", "timestamps": "timestamp", "geometry": "", "text": ""} {
		if got := closestType(in); got != want {
			t.Errorf("closestType(%q) = %q, want %q", in, got, want)
		}
	}
}
