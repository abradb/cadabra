package visualize

import (
	"bytes"
	"encoding/xml"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// blog is a schema with the relationships a diagram shows: required and optional
// foreign keys, a one-to-one (a unique foreign key), an identifying one (part of the
// primary key), a self-reference, an enum and a view.
const blog = `
db "postgres" {
  name = "blog"
}

enum "user_status" {
  values = ["active", "suspended"]
}

table "users" {
  column "id" {
    type        = bigint
    primary_key = true
  }
  column "email" {
    type     = "varchar(255)"
    not_null = true
    unique   = true
  }
  column "status" {
    type     = "enum.user_status"
    not_null = true
  }
  column "invited_by" {
    type = bigint
  }
  foreign_key "fk_users_inviter" {
    columns     = ["invited_by"]
    references  = "users"
    ref_columns = ["id"]
  }
}

table "profiles" {
  column "user_id" {
    type        = bigint
    primary_key = true
  }
  column "bio" {
    type = text
  }
  foreign_key "fk_profiles_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}

table "posts" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "author_id" {
    type     = bigint
    not_null = true
  }
  column "editor_id" {
    type = bigint
  }
  column "price" {
    type = "numeric(10,2)"
  }
  column "title" {
    type     = "varchar(200)"
    not_null = true
  }
  foreign_key "fk_posts_author" {
    columns     = ["author_id"]
    references  = "users"
    ref_columns = ["id"]
  }
  foreign_key "fk_posts_editor" {
    columns     = ["editor_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}

table "post_tags" {
  column "post_id" {
    type     = integer
    not_null = true
  }
  column "tag" {
    type     = "varchar(50)"
    not_null = true
  }
  primary_key = ["post_id", "tag"]
  foreign_key "fk_post_tags_post" {
    columns     = ["post_id"]
    references  = "posts"
    ref_columns = ["id"]
    on_delete   = "cascade"
  }
}

view "author_stats" {
  as = "SELECT u.id, count(p.id) AS posts FROM users u LEFT JOIN posts p ON p.author_id = u.id GROUP BY u.id"
}
`

// multi has tables in two schemas, with a foreign key between them.
const multi = `
db "postgres" {
  name = "shop"
}

table "customers" {
  column "id" {
    type        = integer
    primary_key = true
  }
}

table "orders" {
  schema = "billing"
  column "id" {
    type        = integer
    primary_key = true
  }
  column "customer_id" {
    type     = integer
    not_null = true
  }
  foreign_key "fk_orders_customer" {
    columns     = ["customer_id"]
    references  = "customers"
    ref_schema  = "public"
    ref_columns = ["id"]
  }
}

table "invoices" {
  schema = "billing"
  column "id" {
    type        = integer
    primary_key = true
  }
  column "order_id" {
    type     = integer
    not_null = true
    unique   = true
  }
  foreign_key "fk_invoices_order" {
    columns     = ["order_id"]
    references  = "orders"
    ref_columns = ["id"]
  }
}
`

func parse(t *testing.T, src string) *schema.Schema {
	t.Helper()
	s, err := lang.ParseBytes([]byte(src), "schema.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// render returns the diagram in every format, by file extension.
func render(t *testing.T, d *Diagram) map[string]string {
	t.Helper()
	out := map[string]string{}
	for ext, write := range map[string]func(io.Writer, *Diagram) error{
		".mmd": WriteMermaid, ".dot": WriteDOT, ".svg": WriteSVG,
	} {
		var b bytes.Buffer
		if err := write(&b, d); err != nil {
			t.Fatal(err)
		}
		out[ext] = b.String()
	}
	checkMermaid(t, out[".mmd"])
	checkDOT(t, out[".dot"])
	checkSVG(t, out[".svg"])
	return out
}

// golden compares each output with testdata/<name><ext>, or with -update writes it.
func golden(t *testing.T, name string, outputs map[string]string) {
	t.Helper()
	for ext, got := range outputs {
		path := filepath.Join("testdata", name+ext)
		if *update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run go test ./visualize -update to create it)", err)
		}
		if got != string(want) {
			t.Errorf("%s differs from the golden file (run go test ./visualize -update after checking the change):\n%s", path, got)
		}
	}
}

func TestGolden_Blog(t *testing.T) {
	s := parse(t, blog)
	golden(t, "blog", render(t, Build(s, Options{})))
	golden(t, "blog_views_enums", render(t, Build(s, Options{Views: true, Enums: true})))
	golden(t, "blog_keys", render(t, Build(s, Options{Columns: ColumnsKeys})))
	golden(t, "blog_none", render(t, Build(s, Options{Columns: ColumnsNone, Views: true})))
}

func TestGolden_MultiSchema(t *testing.T) {
	golden(t, "multi", render(t, Build(parse(t, multi), Options{})))
}

// TestMySQLSchemaFilter filters by the connected database's name, which MySQL
// introspection reads as public, alone and with another database.
func TestMySQLSchemaFilter(t *testing.T) {
	src := strings.Replace(multi, `db "postgres"`, `db "mysql"`, 1)
	s := parse(t, src)
	for _, tc := range []struct {
		schemas []string
		want    string
		edges   int
	}{
		{[]string{"shop"}, "customers", 0},
		{[]string{"shop", "billing"}, "invoices orders customers", 2},
		{[]string{"public"}, "customers", 0},
	} {
		d := Build(s, Options{DatabaseName: "shop", Schemas: tc.schemas})
		var got []string
		for _, n := range d.Nodes {
			got = append(got, n.Name)
		}
		if strings.Join(got, " ") != tc.want || len(d.Edges) != tc.edges {
			t.Errorf("%v: drew %v with %d edges, want %s with %d", tc.schemas, got, len(d.Edges), tc.want, tc.edges)
		}
	}
}

func TestGolden_MySQLDatabaseName(t *testing.T) {
	src := strings.Replace(multi, `db "postgres"`, `db "mysql"`, 1)
	src = strings.ReplaceAll(src, `ref_schema  = "public"`, ``)
	src = strings.ReplaceAll(src, `references  = "customers"`, `references  = "customers"
    ref_schema  = "public"`)
	// MySQL reads the connected database as public: every format shows its name, and
	// the IDs use it, with or without a plan.
	s := parse(t, src)
	for _, d := range []*Diagram{
		Build(s, Options{DatabaseName: "shop"}),
		BuildDiff(s, nil, Options{DatabaseName: "shop"}),
	} {
		out := render(t, d)
		if !strings.Contains(out[".mmd"], `"shop.customers" {`) ||
			!strings.Contains(out[".mmd"], `"shop.customers" ||..o{ "billing.orders" : "customer_id"`) ||
			!strings.Contains(out[".dot"], `label=<<B>shop</B>>;`) || !strings.Contains(out[".svg"], ">shop.customers<") {
			t.Errorf("the connected database should show by its name:\n%s\n%s", out[".mmd"], out[".dot"])
		}
		for ext, o := range out {
			if strings.Contains(o, "public") {
				t.Errorf("%s output shows public:\n%s", ext, o)
			}
		}
	}
	// PostgreSQL's public schema keeps its name.
	out := render(t, Build(parse(t, multi), Options{DatabaseName: "shop"}))
	if !strings.Contains(out[".mmd"], `"public.customers" {`) || strings.Contains(out[".mmd"], "shop") {
		t.Errorf("PostgreSQL output changed:\n%s", out[".mmd"])
	}
}

// TestDeterministic draws the same schema, declared in another order, and requires the
// same output.
func TestDeterministic(t *testing.T) {
	s := parse(t, blog)
	var first map[string]string
	for i := 0; i < 5; i++ {
		// Reverse the tables and their foreign keys each time.
		for l, r := 0, len(s.Tables)-1; l < r; l, r = l+1, r-1 {
			s.Tables[l], s.Tables[r] = s.Tables[r], s.Tables[l]
		}
		for _, tb := range s.Tables {
			fks := tb.ForeignKeys
			for l, r := 0, len(fks)-1; l < r; l, r = l+1, r-1 {
				fks[l], fks[r] = fks[r], fks[l]
			}
		}
		out := render(t, Build(s, Options{Views: true, Enums: true}))
		if first == nil {
			first = out
			continue
		}
		for ext := range out {
			if out[ext] != first[ext] {
				t.Fatalf("%s output changed with the declaration order:\n%s\nvs\n%s", ext, first[ext], out[ext])
			}
		}
	}
}

func TestCardinality(t *testing.T) {
	d := Build(parse(t, blog), Options{})
	var b bytes.Buffer
	if err := WriteMermaid(&b, d); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"users" ||..o{ "posts" : "author_id"`,   // required, many
		`"users" |o..o{ "posts" : "editor_id"`,   // optional, many
		`"users" ||--o| "profiles" : "user_id"`,  // the primary key: one to one, identifying
		`"posts" ||--o{ "post_tags" : "post_id"`, // part of the primary key: identifying
		`"users" |o..o{ "users" : "invited_by"`,  // a self-reference
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %s in:\n%s", want, b.String())
		}
	}
}

func TestFilters(t *testing.T) {
	s := parse(t, multi)
	names := func(d *Diagram) string {
		var out []string
		for _, n := range d.Nodes {
			out = append(out, n.Schema+"."+n.Name)
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct {
		opts Options
		want string
	}{
		{Options{}, "billing.invoices billing.orders public.customers"},
		{Options{Schemas: []string{"billing"}}, "billing.invoices billing.orders"},
		{Options{Tables: []string{"o*"}}, "billing.orders"},
		{Options{Tables: []string{"billing.*"}}, "billing.invoices billing.orders"},
		{Options{Exclude: []string{"*.orders", "customers"}}, "billing.invoices"},
		{Options{Tables: []string{"nothing"}}, ""},
	} {
		d := Build(s, tc.opts)
		if got := names(d); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.opts, got, tc.want)
		}
		// An edge to a table left out is left out.
		for _, e := range d.Edges {
			if !contains(d.Nodes, e.From) || !contains(d.Nodes, e.To) {
				t.Errorf("%+v: edge to a node not drawn", tc.opts)
			}
		}
	}
	if err := CheckPatterns([]string{"[a-"}); err == nil {
		t.Error("expected an error for a bad pattern")
	}
	// One schema left: no schema prefix.
	d := Build(s, Options{Schemas: []string{"billing"}})
	if d.MultiSchema || d.Nodes[0].Label != "invoices" {
		t.Errorf("one schema should not be shown: %+v", d.Nodes[0])
	}
}

func contains(nodes []*Node, n *Node) bool {
	for _, m := range nodes {
		if m == n {
			return true
		}
	}
	return false
}

// TestEnumsFollowTables shows an enum a shown table uses, even when the filters don't
// match it, and leaves out one only a hidden table uses.
func TestEnumsFollowTables(t *testing.T) {
	s := parse(t, blog+`
enum "unused" {
  values = ["x"]
}
table "audit" {
  column "level" {
    type = "enum.audit_level"
  }
}
enum "audit_level" {
  values = ["info"]
}
`)
	d := Build(s, Options{Enums: true, Tables: []string{"users", "unused"}})
	var got []string
	for _, n := range d.Nodes {
		got = append(got, n.Name)
	}
	if strings.Join(got, " ") != "unused user_status users" {
		t.Errorf("got %v", got)
	}
}

func TestDiff(t *testing.T) {
	current := parse(t, blog)
	desired := parse(t, strings.NewReplacer(
		// Drop post_tags, change a type, add a column and a table, drop a column.
		`table "post_tags" {`, `table "old_post_tags" {`,
		`type = "numeric(10,2)"`, `type = "numeric(12,2)"`,
		`  column "bio" {
    type = text
  }`, `  column "website" {
    type = text
  }`,
	).Replace(blog)+`
table "comments" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "post_id" {
    type = integer
  }
  foreign_key "fk_comments_post" {
    columns     = ["post_id"]
    references  = "posts"
    ref_columns = ["id"]
  }
}
`)
	ops := schema.Diff(desired, current)
	golden(t, "blog_diff", render(t, BuildDiff(desired, ops, Options{Views: true})))

	d := BuildDiff(desired, ops, Options{})
	status := map[string]Status{}
	for _, n := range d.Nodes {
		status[n.Name] = n.Status
		for _, r := range n.Rows {
			status[n.Name+"."+r.Name] = r.Status
		}
	}
	for name, want := range map[string]Status{
		"comments": Added, "old_post_tags": Added, "post_tags": Dropped, "posts": Changed,
		"posts.price": Changed, "profiles.website": Added, "profiles.bio": Dropped, "users": Unchanged,
		"posts.title": Unchanged,
	} {
		if status[name] != want {
			t.Errorf("%s: status %v, want %v", name, status[name], want)
		}
	}
	for _, e := range d.Edges {
		if e.From.Name == "post_tags" && e.Status != Dropped {
			t.Errorf("an edge of a dropped table should be dropped")
		}
	}
}

// hostile returns a schema whose names try to break out of each format.
func hostile() *schema.Schema {
	long := strings.Repeat("x", 300)
	names := []string{
		`users"] ; %%{init: {"theme":"dark"}}%%`,
		"two\nlines\r\nclick users call alert(1)",
		`<script>alert(1)</script>`,
		"`md` **bold** #lt; &amp; \\N \\L",
		"direction TB",
		"pk",
		"fk-x",
		"名前",
		"emoji\U0001F600 zero\u200bwidth \u202eevil",
		long,
		"",
		`a}b{c|o--o{d`,
		"tab\tand\x00nul\x7f",
		"style",
	}
	s := &schema.Schema{Database: schema.DatabaseConfig{Type: "postgres"}}
	var prev *schema.Table
	for i, name := range names {
		other := `col"` + name
		t := &schema.Table{Name: name, SchemaName: "public", PrimaryKey: []string{name}, Columns: []*schema.Column{
			{Name: name, Type: schema.ColumnType{Generic: "integer"}, PrimaryKey: true, NotNull: true},
			{Name: other, Type: schema.ColumnType{Native: &names[(i+1)%len(names)]}},
		}}
		if prev != nil {
			t.ForeignKeys = []*schema.ForeignKey{{Name: name, Columns: []string{other}, References: prev.Name, RefColumns: []string{prev.Name}}}
		}
		s.Tables = append(s.Tables, t)
		prev = t
	}
	s.Enums = []*schema.Enum{{Name: names[0], SchemaName: "public", Values: names}}
	s.Tables[0].Columns = append(s.Tables[0].Columns, &schema.Column{Name: "e", Type: schema.ColumnType{Generic: "enum." + names[0]}})
	s.Views = []*schema.View{{Name: names[2], SchemaName: "public", Definition: "SELECT 1",
		Columns: []schema.ViewColumn{{Name: names[3], Type: names[1]}}}}
	// The same names in another schema, for qualified labels.
	s.Tables = append(s.Tables, &schema.Table{Name: names[0], SchemaName: names[1],
		Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}}}})
	return s
}

func TestHostileNames(t *testing.T) {
	d := Build(hostile(), Options{Views: true, Enums: true})
	ids := map[string]bool{}
	for _, n := range d.Nodes {
		if !regexp.MustCompile(`^[A-Za-z0-9_.]{1,60}$`).MatchString(n.ID) {
			t.Errorf("unsafe ID %q", n.ID)
		}
		if ids[strings.ToLower(n.ID)] {
			t.Errorf("duplicate ID %q", n.ID)
		}
		ids[strings.ToLower(n.ID)] = true
	}
	outputs := render(t, d)
	golden(t, "hostile", outputs)
	for ext, out := range outputs {
		for _, bad := range []string{"<script", "%%{", "\x00", "\u202e"} {
			if strings.Contains(out, bad) && (ext == ".mmd" || bad != "%%{") {
				t.Errorf("%s output contains %q", ext, bad)
			}
		}
	}
}

// Mermaid's grammar (erDiagram.jison, Mermaid 10.5 to 11), line by line: entities by
// quoted safe ID with an optional quoted alias, attributes as two words with keys and
// a comment, and relationships.
var (
	mmdEntity   = regexp.MustCompile(`^    "[A-Za-z0-9_.]+"(\["[^"%\r\n\v\x08\\]+"\])?( \{)?$`)
	mmdWord     = `[A-Za-z_][A-Za-z0-9_()\[\]-]*`
	mmdAttr     = regexp.MustCompile(`^        (` + mmdWord + `) (` + mmdWord + `)( (PK|FK|UK)(,(PK|FK|UK))*)?( "[^"]*")?$`)
	mmdRel      = regexp.MustCompile(`^    "[A-Za-z0-9_.]+" (\|\||\|o|\}o)(--|\.\.)(o\{|o\||\|\|) "[A-Za-z0-9_.]+" : "[^"]*"$`)
	mmdKeyStart = regexp.MustCompile(`(?i)^(pk|fk|uk)(\W|$)`)
	mmdDirect   = regexp.MustCompile(`(?i)direction\s+(tb|bt|rl|lr)`)
)

// checkMermaid fails unless every line of out is one Mermaid reads as intended, and out
// has nothing Mermaid's preprocessing acts on: directives and comments (%), tags,
// entity codes (#x;, &x;), Markdown strings (backticks), or a direction statement.
func checkMermaid(t *testing.T, out string) {
	t.Helper()
	if strings.ContainsAny(out, "%<>#&`\\\r\t") || mmdDirect.MatchString(out) {
		t.Errorf("Mermaid output contains text Mermaid would act on:\n%s", out)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if lines[0] != "erDiagram" {
		t.Errorf("first line %q", lines[0])
	}
	inBlock := false
	for _, line := range lines[1:] {
		switch {
		case inBlock && line == "    }":
			inBlock = false
		case inBlock:
			m := mmdAttr.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("bad attribute line %q", line)
			} else if mmdKeyStart.MatchString(m[1]) || mmdKeyStart.MatchString(m[2]) {
				t.Errorf("attribute word read as a key in %q", line)
			}
		case mmdEntity.MatchString(line):
			inBlock = strings.HasSuffix(line, "{")
		case mmdRel.MatchString(line):
		default:
			t.Errorf("bad line %q", line)
		}
	}
	if inBlock {
		t.Error("unclosed entity block")
	}
}

// checkDOT fails unless each HTML-like label is well-formed XML and every other line
// is a statement of the forms WriteDOT writes.
func checkDOT(t *testing.T, out string) {
	t.Helper()
	rest := out
	for {
		i := strings.Index(rest, "[label=<\n")
		if i < 0 {
			break
		}
		end := strings.Index(rest[i:], "\n"+indentOf(rest, i)+">];")
		if end < 0 {
			t.Fatalf("unterminated label in:\n%s", out)
		}
		label := rest[i+len("[label=<\n") : i+end]
		checkXML(t, "<x>"+label+"</x>", nil)
		rest = rest[i+end+1:]
	}
	if regexp.MustCompile(`<(FONT[^>]*|B|S)></`).MatchString(out) {
		t.Errorf("DOT output has an empty element, which Graphviz rejects:\n%s", out)
	}
	if strings.Contains(out, "\\") {
		t.Errorf("DOT output contains a backslash:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "label=<<B>") {
			// A cluster label.
			checkXML(t, "<x>"+strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "label=<"), ">;")+"</x>", nil)
		}
	}
}

func indentOf(s string, i int) string {
	start := strings.LastIndex(s[:i], "\n") + 1
	return s[start:i][:len(s[start:i])-len(strings.TrimLeft(s[start:i], " "))]
}

// checkSVG fails unless out is well-formed XML with only the elements and attributes
// WriteSVG draws: no scripts, styles, links or references to other files.
func checkSVG(t *testing.T, out string) {
	t.Helper()
	allowed := map[string]bool{"svg": true, "title": true, "rect": true, "path": true, "text": true, "g": true, "circle": true}
	checkXML(t, out, allowed)
	for _, bad := range []string{"href", "url(", "<script", "<style", "foreignObject", "<!", "<?"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(bad)) {
			t.Errorf("SVG contains %q", bad)
		}
	}
}

func checkXML(t *testing.T, doc string, allowed map[string]bool) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	dec.Strict = true
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, doc)
		}
		if se, ok := tok.(xml.StartElement); ok && allowed != nil {
			if !allowed[se.Name.Local] {
				t.Errorf("unexpected element %q", se.Name.Local)
			}
			for _, a := range se.Attr {
				if name := strings.ToLower(a.Name.Local); strings.HasPrefix(name, "on") || strings.Contains(name, "href") || a.Name.Space != "" {
					t.Errorf("unexpected attribute %q", a.Name.Local)
				}
			}
		}
	}
}

func TestEscapers(t *testing.T) {
	for in, want := range map[string]string{
		"users":          "users",
		"a b":            "a_b",
		`"%%{init}%%"`:   "____init____",
		"名前":             "名前",
		"x<y>&z#1;":      "x_y__z_1_",
		"":               "_",
		"direction  TB":  "direction__TB",
		"a\u0301":        "a\u0301", // a combining mark
		"zero\u200bw":    "zero_w",
		"(a),b:c/d+e@f$": "(a),b:c/d+e@f$",
	} {
		if got := mermaidText(in); got != want {
			t.Errorf("mermaidText(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"varchar(255)":     "varchar(255)",
		"numeric(10,2)":    "numeric(10-2)",
		"enum.user_status": "enum-user_status",
		"double precision": "double_precision",
		"pk":               "_pk",
		"PK":               "_PK",
		"Uk-1":             "_Uk-1",
		"pkey":             "pkey",
		"fk_id":            "fk_id",
		"1st":              "_1st",
		"名前":               "__",
		"":                 "_",
		"int[]":            "int[]",
	} {
		if got := mermaidWord(in); got != want {
			t.Errorf("mermaidWord(%q) = %q, want %q", in, got, want)
		}
	}
	if got := xmlText("<a href=\"x\">&'\\\n\x01\u202e"); got != "&lt;a href=&quot;x&quot;&gt;&amp;&#39;&#92; \uFFFD\uFFFD" {
		t.Errorf("xmlText: %q", got)
	}
	if got := xmlText(string([]byte{0xff, 'a'})); got != "\uFFFDa" {
		t.Errorf("xmlText of invalid UTF-8: %q", got)
	}
	long := strings.Repeat("é", 100)
	if got := mermaidText(long); len([]rune(got)) != maxLabel || !strings.HasSuffix(got, "...") {
		t.Errorf("long names should be cut to %d runes: %q", maxLabel, got)
	}
	// Nodes come sorted, so Users comes before users, but the lower-case spelling keeps
	// the clean ID.
	nodes := []*Node{
		{Schema: "public", Name: "Users"},
		{Schema: "public", Name: "a b"},
		{Schema: "public", Name: "a\nb"},
		{Schema: "public", Name: "users"},
		{Schema: "public", Name: "users_2"},
	}
	assignIDs(nodes, false)
	var got []string
	for _, n := range nodes {
		got = append(got, n.ID)
	}
	if want := "Users_3 a_b a_b_2 users users_2"; strings.Join(got, " ") != want {
		t.Errorf("IDs %q, want %q", strings.Join(got, " "), want)
	}
	qualified := []*Node{{SchemaLabel: "app", Name: "users"}, {SchemaLabel: "public", Name: "Users"}}
	assignIDs(qualified, true)
	if qualified[0].ID != "app.users" || qualified[1].ID != "public.Users" {
		t.Errorf("qualified IDs %q %q", qualified[0].ID, qualified[1].ID)
	}
}
