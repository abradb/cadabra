package lang

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestParse_Function(t *testing.T) {
	s, err := ParseBytes([]byte(`
function "add" {
  schema   = "app"
  language = "PLpgSQL"
  arg "a" {
    type = integer
  }
  arg "b" {
    type    = "int"
    mode    = "IN"
    default = "1"
  }
  arg "" {
    type = native("text")
    mode = "variadic"
  }
  returns    = "integer"
  volatility = "VOLATILE"
  parallel   = "safe"
  strict     = true
  security   = "Definer"
  set        = { search_path = "app, pg_temp" }
  body = <<-EOT
    BEGIN
      RETURN a + b;
    END;
  EOT
}
`), "s.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	f := s.Functions[0]
	if f.SchemaName != "app" || f.Language != "plpgsql" || f.Volatility != "" || f.Parallel != "safe" || !f.Strict ||
		f.Security != "definer" || f.Set["search_path"] != "app, pg_temp" || f.Source != "s.cadabra:2" {
		t.Errorf("function = %+v", f)
	}
	if len(f.Args) != 3 || f.Args[0].Type != "integer" || f.Args[1].Mode != "" || *f.Args[1].Default != "1" ||
		f.Args[2].Name != "" || f.Args[2].Type != "text" || f.Args[2].Mode != "variadic" {
		t.Errorf("args = %+v", f.Args)
	}
	if f.Body != "BEGIN\n  RETURN a + b;\nEND;\n" {
		t.Errorf("body = %q", f.Body)
	}
}

// hostileBodies are routine bodies with everything that could end or change an HCL
// string or heredoc, or a dollar quote.
var hostileBodies = []string{
	"SELECT 1",
	"BEGIN\n  RETURN 'it''s'; -- \"quoted\" $$ $tag$ ${x} %{y} \\n \\\n  EOT\nEOT\nEND;",
	"\n    indented first\n\tand a tab\n  \n",
	"no newline at the end ${x}\nsecond line $$",
	"windows\r\nline ends",
	"\x00nul and   separators\n",
	"  leading\n    all indented\n",
	"%{ if true }x%{ endif }\n<<EOT\n",
}

func TestWriteFunction_HostileBodiesRoundTrip(t *testing.T) {
	for _, body := range hostileBodies {
		def := "'a''b' || $$x$$"
		in := &schema.Schema{Functions: []*schema.Function{{Name: `odd"name${x}`, SchemaName: "public", Language: "sql",
			Returns: "text", Body: body, Set: map[string]string{"search_path": `"$user", public`, "plpgsql.extra_warnings": "all"},
			Args: []schema.FunctionArg{{Name: "a b", Type: "text", Default: &def}}}}}
		var b bytes.Buffer
		if err := WriteSchema(in, &b); err != nil {
			t.Fatal(err)
		}
		out, err := ParseBytes(b.Bytes(), "x.cadabra")
		if err != nil {
			t.Fatalf("body %q: %v\n%s", body, err, b.String())
		}
		f := out.Functions[0]
		if strings.TrimRight(f.Body, "\n") != strings.TrimRight(body, "\n") || f.Name != in.Functions[0].Name ||
			*f.Args[0].Default != def || f.Args[0].Name != "a b" || f.Set["plpgsql.extra_warnings"] != "all" ||
			f.Set["search_path"] != `"$user", public` {
			t.Errorf("body %q came back as %q, function %+v\n%s", body, f.Body, f, b.String())
		}
		if strings.Contains(body, "\n") && !strings.ContainsAny(body, "\r\x00 ") && !strings.Contains(b.String(), "<<") {
			t.Errorf("body %q is not written as a heredoc:\n%s", body, b.String())
		}
	}
}

func TestParse_Procedure(t *testing.T) {
	s, err := ParseBytes([]byte(`
function "f" {
  language = "sql"
  returns  = "int"
  body     = "SELECT 1"
}

procedure "cleanup" {
  language = "plpgsql"
  arg "days" {
    type = integer
  }
  arg "removed" {
    type = bigint
    mode = "inout"
  }
  security = "definer"
  body     = "BEGIN DELETE FROM sessions; END"
}
`), "s.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	p := s.Functions[1]
	if !p.Procedure || p.Name != "cleanup" || p.Source != "s.cadabra:8" || s.Functions[0].Source != "s.cadabra:2" ||
		p.Label("postgres") != "cleanup(integer, bigint)" {
		t.Errorf("procedure = %+v", p)
	}
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil || !strings.Contains(b.String(), `procedure "cleanup" {`) {
		t.Errorf("written: %v\n%s", err, b.String())
	}
}
