//go:build integration

// Package integration runs plan/apply/inspect round-trips against real databases.
//
// Start the databases with `docker compose up -d --wait`, then run
// `make test-integration` (or `go test -tags integration ./integration/...`).
// Override the admin connection URLs with CADABRA_TEST_POSTGRES_URL and
// CADABRA_TEST_MYSQL_URL. Each test creates and drops its own database.
package integration

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

const composeHint = "is the test database running? Start it with `docker compose up -d --wait`"

// adminConfig turns an admin URL into a provider config map. urlEnv overrides the
// whole URL; portEnv overrides just the port of the fallback URL (matching the port
// overrides in docker-compose.yml).
func adminConfig(t *testing.T, urlEnv, portEnv, fallback string) map[string]string {
	t.Helper()
	raw := os.Getenv(urlEnv)
	if raw == "" {
		raw = fallback
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parsing %s: %v", urlEnv, err)
	}
	if port := os.Getenv(portEnv); port != "" && os.Getenv(urlEnv) == "" {
		u.Host = u.Hostname() + ":" + port
	}
	cfg := map[string]string{
		"host": u.Hostname(),
		"port": u.Port(),
		"name": strings.TrimPrefix(u.Path, "/"),
	}
	if u.User != nil {
		cfg["user"] = u.User.Username()
		if p, ok := u.User.Password(); ok {
			cfg["password"] = p
		}
	}
	for k, v := range u.Query() {
		cfg[k] = v[0]
	}
	return cfg
}

// uniqueDBName returns a database name that won't collide across tests or runs.
func uniqueDBName() string {
	return fmt.Sprintf("cadabra_it_%d", time.Now().UnixNano())
}

func withName(cfg map[string]string, name string) map[string]string {
	out := make(map[string]string, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	out["name"] = name
	return out
}

// writeProject writes db.cadabra and schema.cadabra into dir.
func writeProject(t *testing.T, dir, providerType string, cfg map[string]string, schemaHCL string) {
	t.Helper()
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var db strings.Builder
	fmt.Fprintf(&db, "db %q {\n", providerType)
	for _, k := range keys {
		fmt.Fprintf(&db, "  %s = %q\n", k, cfg[k])
	}
	db.WriteString("}\n")

	if err := os.WriteFile(filepath.Join(dir, "db.cadabra"), []byte(db.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "schema.cadabra"), []byte(schemaHCL), 0o644); err != nil {
		t.Fatal(err)
	}
}

func plan(t *testing.T, dir string) *planner.Plan {
	t.Helper()
	p := &planner.Planner{SchemaDir: dir}
	result, err := p.GeneratePlan()
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	return result
}

// planError plans dir and returns the error, failing the test if planning succeeds.
func planError(t *testing.T, dir string) error {
	t.Helper()
	p := &planner.Planner{SchemaDir: dir}
	result, err := p.GeneratePlan()
	if err == nil {
		t.Fatalf("expected plan to fail, got %d operations:\n%s", len(result.Operations), describeOps(result.Operations))
	}
	return err
}

// applyAndConverge plans and applies the schema in dir, then requires that planning
// again shows no changes.
func applyAndConverge(t *testing.T, dir string) *planner.Plan {
	t.Helper()
	result := plan(t, dir)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	return result
}

func apply(t *testing.T, dir string, result *planner.Plan) {
	t.Helper()
	p := &planner.Planner{SchemaDir: dir}
	if err := p.ApplyPlan(result); err != nil {
		t.Fatalf("apply: %v\nSQL:\n%s", err, strings.Join(result.SQL, "\n"))
	}
}

// requireNoChanges fails if a plan still has operations, listing them for diagnosis.
func requireNoChanges(t *testing.T, result *planner.Plan) {
	t.Helper()
	if len(result.Operations) == 0 {
		return
	}
	t.Fatalf("expected no changes, got %d operations:\n%s\nSQL:\n%s",
		len(result.Operations), describeOps(result.Operations), strings.Join(result.SQL, "\n"))
}

// requireOps fails unless every wanted operation type appears in the plan.
func requireOps(t *testing.T, result *planner.Plan, want ...schema.OperationType) {
	t.Helper()
	have := map[schema.OperationType]bool{}
	for _, op := range result.Operations {
		have[op.Type] = true
	}
	var missing []string
	for _, w := range want {
		if !have[w] {
			missing = append(missing, w.String())
		}
	}
	if len(missing) > 0 {
		t.Fatalf("plan is missing %v; got:\n%s", missing, describeOps(result.Operations))
	}
}

func describeOps(ops []schema.Operation) string {
	var b strings.Builder
	for _, op := range ops {
		fmt.Fprintf(&b, "  %s %s.%s", op.Type, op.SchemaName, op.Table)
		switch {
		case op.View != nil && op.Index != nil:
			fmt.Fprintf(&b, " view=%s index=%s", op.View.Name, op.Index.Name)
		case op.View != nil:
			fmt.Fprintf(&b, " view=%s rebuild=%v as=%q", op.View.Name, op.Rebuild, op.View.Definition)
			if op.OldView != nil {
				fmt.Fprintf(&b, " old=%q", op.OldView.Definition)
			}
		case op.Column != nil:
			fmt.Fprintf(&b, " column=%s", op.Column.Name)
		case op.NewColumn != nil:
			fmt.Fprintf(&b, " column=%s old=%+v new=%+v", op.NewColumn.Name, *op.OldColumn, *op.NewColumn)
		case op.Index != nil:
			fmt.Fprintf(&b, " index=%s", op.Index.Name)
		case op.ForeignKey != nil:
			fmt.Fprintf(&b, " fk=%s", op.ForeignKey.Name)
		case op.Check != nil:
			fmt.Fprintf(&b, " check=%s expr=%q", op.Check.Name, op.Check.Expr)
		case op.Enum != nil:
			fmt.Fprintf(&b, " enum=%s values=%v", op.Enum.Name, op.Enum.Values)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// inspectInto mirrors `cadabra inspect --output dir`: introspect the database and
// write the result (including the db block) to dir/main.cadabra. It sets DB_PASSWORD
// for the rest of the test so the generated db block can connect.
func inspectInto(t *testing.T, providerType string, cfg map[string]string, schemaNames []string, dir string) *schema.Schema {
	t.Helper()
	s := introspect(t, providerType, cfg, schemaNames)
	s.Database.Type = providerType
	s.Database.Config = cfg

	f, err := os.Create(filepath.Join(dir, "main.cadabra"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lang.WriteSchema(s, f); err != nil {
		t.Fatalf("write schema: %v", err)
	}

	// The password is never written; the db block reads it from DB_PASSWORD.
	out := unaligned(readFile(t, filepath.Join(dir, "main.cadabra")))
	if strings.Contains(out, "password = \"") || !strings.Contains(out, `password = env("DB_PASSWORD")`) {
		t.Fatalf("inspect output must read the password from DB_PASSWORD:\n%s", out)
	}
	t.Setenv("DB_PASSWORD", cfg["password"])
	return s
}

// inspectRoundTrip checks what a user onboarding an existing database does: inspect it,
// plan the output against the same database (no changes), then apply the output to the
// empty database fresh and plan again (no changes). It returns the inspected schema and
// the generated file.
func inspectRoundTrip(t *testing.T, providerType string, cfg, fresh map[string]string, schemaNames []string) (*schema.Schema, string) {
	t.Helper()
	dir := t.TempDir()
	inspected := inspectInto(t, providerType, cfg, schemaNames, dir)
	out := unaligned(readFile(t, filepath.Join(dir, "main.cadabra")))
	if _, err := lang.ParseDir(dir); err != nil {
		t.Fatalf("inspected output does not parse: %v\n%s", err, out)
	}
	if result := plan(t, dir); len(result.Operations) > 0 {
		t.Fatalf("planning the inspected output against the same database: expected no changes, got:\n%s\nSQL:\n%s\ninspected output:\n%s",
			describeOps(result.Operations), strings.Join(result.SQL, "\n"), out)
	}

	// Apply the same file to the fresh database.
	freshDir := t.TempDir()
	inspected.Database.Config = fresh
	f, err := os.Create(filepath.Join(freshDir, "main.cadabra"))
	if err != nil {
		t.Fatal(err)
	}
	if err := lang.WriteSchema(inspected, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	result := plan(t, freshDir)
	apply(t, freshDir, result)
	if again := plan(t, freshDir); len(again.Operations) > 0 {
		t.Fatalf("after applying the inspected output to a fresh database: expected no changes, got:\n%s\nSQL:\n%s\ninspected output:\n%s",
			describeOps(again.Operations), strings.Join(again.SQL, "\n"), out)
	}

	// Inspecting the fresh database gives the same text: inspect -> parse -> apply ->
	// inspect is stable, apart from the db block.
	// On MySQL a schema name may be the database's own name, so use the fresh one's.
	freshNames := make([]string, len(schemaNames))
	for i, n := range schemaNames {
		freshNames[i] = n
		if n == cfg["name"] {
			freshNames[i] = fresh["name"]
		}
	}
	first := schemaText(t, inspected)
	second := schemaText(t, introspect(t, providerType, fresh, freshNames))
	if first != second {
		t.Fatalf("inspecting the database built from the inspected output gives different text.\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	return inspected, out
}

// introspect reads a database the way inspect does.
func introspect(t *testing.T, providerType string, cfg map[string]string, schemaNames []string) *schema.Schema {
	t.Helper()
	prov, err := provider.Get(providerType)
	if err != nil {
		t.Fatal(err)
	}
	if err := prov.Connect(cfg); err != nil {
		t.Fatalf("connect: %v (%s)", err, composeHint)
	}
	defer prov.Close()
	s, err := prov.Introspect(schemaNames)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	if r, ok := prov.(provider.InspectRewriter); ok {
		r.RewriteForInspect(s)
	}
	return s
}

// schemaText is the schema as inspect writes it, without the db block.
func schemaText(t *testing.T, s *schema.Schema) string {
	t.Helper()
	copied := *s
	copied.Database = schema.DatabaseConfig{}
	var b strings.Builder
	if err := lang.WriteSchema(&copied, &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// inspectExpect lists objects that introspection must keep. Without these checks an
// inspect round-trip can pass vacuously, since both sides are read through the same
// introspection code and would lose the same objects.
type inspectExpect struct {
	enums       map[string][]string // enum name -> values
	comments    map[string]string   // "table.column" -> comment
	identities  map[string]string   // "table.column" -> generated mode
	uniques     []string            // "table.column" declared UNIQUE
	checks      []string            // "table.check"
	indexes     []string            // "table.index"
	foreignKeys []string            // "table.fk"
}

func requireInspected(t *testing.T, s *schema.Schema, want inspectExpect) {
	t.Helper()
	tables := map[string]*schema.Table{}
	for _, tbl := range s.Tables {
		tables[tbl.Name] = tbl
	}
	column := func(ref string) *schema.Column {
		tableName, colName, _ := strings.Cut(ref, ".")
		if tbl := tables[tableName]; tbl != nil {
			for _, c := range tbl.Columns {
				if c.Name == colName {
					return c
				}
			}
		}
		return nil
	}
	has := func(ref string, names func(*schema.Table) []string) bool {
		tableName, name, _ := strings.Cut(ref, ".")
		if tbl := tables[tableName]; tbl != nil {
			for _, n := range names(tbl) {
				if n == name {
					return true
				}
			}
		}
		return false
	}

	for name, values := range want.enums {
		var found *schema.Enum
		for _, e := range s.Enums {
			if e.Name == name {
				found = e
			}
		}
		if found == nil {
			t.Errorf("inspect lost enum %q", name)
		} else if strings.Join(found.Values, ",") != strings.Join(values, ",") {
			t.Errorf("enum %q values = %v, want %v", name, found.Values, values)
		}
	}
	for ref, comment := range want.comments {
		if c := column(ref); c == nil || c.Comment == nil || *c.Comment != comment {
			t.Errorf("inspect lost comment on %s (want %q)", ref, comment)
		}
	}
	for ref, mode := range want.identities {
		if c := column(ref); c == nil || c.Generated == nil || *c.Generated != mode {
			t.Errorf("inspect lost identity on %s (want generated = %q)", ref, mode)
		}
	}
	for _, ref := range want.uniques {
		if c := column(ref); c == nil || !c.Unique {
			t.Errorf("inspect lost unique on %s", ref)
		}
	}
	for _, ref := range want.checks {
		if !has(ref, func(tbl *schema.Table) (out []string) {
			for _, ck := range tbl.Checks {
				out = append(out, ck.Name)
			}
			return
		}) {
			t.Errorf("inspect lost check constraint %s", ref)
		}
	}
	for _, ref := range want.indexes {
		if !has(ref, func(tbl *schema.Table) (out []string) {
			for _, idx := range tbl.Indexes {
				out = append(out, idx.Name)
			}
			return
		}) {
			t.Errorf("inspect lost index %s", ref)
		}
	}
	for _, ref := range want.foreignKeys {
		if !has(ref, func(tbl *schema.Table) (out []string) {
			for _, fk := range tbl.ForeignKeys {
				out = append(out, fk.Name)
			}
			return
		}) {
			t.Errorf("inspect lost foreign key %s", ref)
		}
	}
}

// alignedRe matches the spaces WriteSchema adds before = to align a block.
var alignedRe = regexp.MustCompile(`(?m)^(\s*[A-Za-z_]+) +=`)

// unaligned removes the alignment from WriteSchema output, so tests can look for
// attributes as name = value.
func unaligned(s string) string {
	return alignedRe.ReplaceAllString(s, "$1 =")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
