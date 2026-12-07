// Package visualize draws entity-relationship diagrams of a schema as Mermaid, Graphviz
// DOT or SVG.
//
// Names, types and enum values come from schema files, which may be from an untrusted
// pull request, or from a database, so every renderer treats them as untrusted text:
// diagram IDs are generated from them in a safe alphabet (see allocator), and every
// name shown is escaped or sanitised for the output format. The output is deterministic,
// so that a diagram diffs cleanly in a pull request.
package visualize

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// Columns says which columns the diagram shows.
type Columns int

const (
	ColumnsAll  Columns = iota // every column
	ColumnsKeys                // only primary key, foreign key and unique columns
	ColumnsNone                // no columns: only the tables and their relationships
)

// ParseColumns reads a --columns value: all, keys or none.
func ParseColumns(s string) (Columns, error) {
	switch s {
	case "all":
		return ColumnsAll, nil
	case "keys":
		return ColumnsKeys, nil
	case "none":
		return ColumnsNone, nil
	}
	return 0, fmt.Errorf("unknown value %q: use all, keys or none", s)
}

// Options says what the diagram shows.
type Options struct {
	Columns Columns
	Views   bool // views and materialized views, with edges to what they read
	Enums   bool // enums, with edges from the columns that use them

	// Schemas, if not empty, shows only the objects of these schemas.
	Schemas []string
	// Tables, if not empty, shows only the tables and views whose name, or schema.name,
	// matches one of these patterns (path.Match syntax). Exclude hides those that match
	// one of its patterns.
	Tables  []string
	Exclude []string

	// DatabaseName is shown for a MySQL schema read as public, which is the database in
	// the db block.
	DatabaseName string
}

// CheckPatterns returns an error for a pattern path.Match can't use.
func CheckPatterns(patterns []string) error {
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("invalid pattern %q: %w", p, err)
		}
	}
	return nil
}

// Status is what a plan does to an object, in a diagram of the plan.
type Status int

const (
	Unchanged Status = iota
	Added
	Changed
	Dropped
)

// word returns how a diagram labels the status.
func (s Status) word() string {
	switch s {
	case Added:
		return "new"
	case Changed:
		return "changed"
	case Dropped:
		return "dropped"
	}
	return ""
}

// Kind is the kind of object a node is.
type Kind int

const (
	KindTable Kind = iota
	KindView
	KindMaterializedView
	KindEnum
)

func (k Kind) word() string {
	switch k {
	case KindView:
		return "view"
	case KindMaterializedView:
		return "materialized view"
	case KindEnum:
		return "enum"
	}
	return "table"
}

// Diagram is a schema, filtered and ready to draw.
type Diagram struct {
	Nodes []*Node // by schema, then name
	Edges []*Edge // by From, then To, then label
	// MultiSchema is set when the nodes are in more than one schema: labels then
	// include the schema, and DOT groups the nodes by schema.
	MultiSchema bool
	// Diff is set when the diagram shows a plan's changes.
	Diff bool
}

// Node is a table, view or enum.
type Node struct {
	Kind   Kind
	Schema string // never "": public by default
	Name   string
	ID     string // unique, in [A-Za-z0-9_.] (see allocator)
	Label  string // the name to show, raw: schema.name in a MultiSchema diagram
	Rows   []*Row // columns, or an enum's values
	Status Status

	// SchemaLabel is the schema's name as shown: the database name for MySQL's public.
	SchemaLabel string
}

// Row is a column of a table or view, or a value of an enum.
type Row struct {
	Name    string // raw
	Type    string // raw; "" for an enum value
	PK      bool
	FK      bool
	UK      bool
	NotNull bool
	Status  Status
	Was     string // a changed column's type before the change, when it changes
}

// EdgeKind is what an edge stands for.
type EdgeKind int

const (
	EdgeForeignKey EdgeKind = iota
	EdgeViewUses            // a view reads a table or view
	EdgeEnum                // a column has an enum type
)

// Edge goes from a child (the table with the foreign key, the view, the column of an
// enum type) to its parent (the referenced table, what the view reads, the enum).
type Edge struct {
	Kind     EdgeKind
	From, To *Node
	// FromRow and ToRow are the indexes in From.Rows and To.Rows of the first column of
	// the foreign key and of the referenced columns, or -1 when the row isn't shown.
	FromRow, ToRow int
	Columns        []string // raw: the foreign key's columns, or the enum column

	// Cardinality: ParentOptional when a child row can have no parent (a nullable
	// column), ChildUnique when a parent row has at most one child (the columns are
	// unique), and Identifying when the foreign key is part of the child's primary key.
	ParentOptional bool
	ChildUnique    bool
	Identifying    bool

	Status Status
}

// Build returns the diagram of schema s.
func Build(s *schema.Schema, opts Options) *Diagram {
	return build(s, nil, opts)
}

// BuildDiff returns the diagram of declared schema desired with what plan operations
// ops change marked, and the tables, columns, foreign keys, views and enums they drop
// taken from the operations, which hold them as the database has them.
func BuildDiff(desired *schema.Schema, ops []schema.Operation, opts Options) *Diagram {
	return build(desired, &changes{ops: ops}, opts)
}

// changes is what a plan changes, for BuildDiff.
type changes struct {
	ops []schema.Operation
}

func orPublic(s string) string {
	if s == "" {
		return "public"
	}
	return s
}

func objKey(schemaName, name string) string { return orPublic(schemaName) + "\x00" + name }

// diffState is the status of each object and column a plan changes.
type diffState struct {
	tables, views, enums map[string]Status
	columns              map[string]map[string]Status // by table key, then column
	was                  map[string]map[string]string // a changed column's old type
	fks                  map[string]map[string]Status // by table key, then foreign key name
	droppedTables        []*schema.Table
	droppedColumns       map[string][]*schema.Column
	droppedFKs           map[string][]*schema.ForeignKey
	droppedViews         []*schema.View
	droppedEnums         []*schema.Enum
}

func newDiffState(c *changes) *diffState {
	d := &diffState{
		tables: map[string]Status{}, views: map[string]Status{}, enums: map[string]Status{},
		columns: map[string]map[string]Status{}, was: map[string]map[string]string{},
		fks: map[string]map[string]Status{}, droppedColumns: map[string][]*schema.Column{},
		droppedFKs: map[string][]*schema.ForeignKey{},
	}
	setCol := func(m map[string]map[string]Status, table, name string, st Status) {
		if m[table] == nil {
			m[table] = map[string]Status{}
		}
		if old, ok := m[table][name]; ok && old != st {
			st = Changed // dropped and added again
		}
		m[table][name] = st
	}
	changeTable := func(key string) {
		if d.tables[key] == Unchanged {
			d.tables[key] = Changed
		}
	}
	for _, op := range c.ops {
		key := objKey(op.SchemaName, op.Table)
		switch op.Type {
		case schema.OpCreateTable:
			d.tables[key] = Added
		case schema.OpDropTable:
			d.tables[key] = Dropped
			if op.TableDef != nil {
				d.droppedTables = append(d.droppedTables, op.TableDef)
			}
		case schema.OpAddColumn:
			changeTable(key)
			setCol(d.columns, key, op.Column.Name, Added)
		case schema.OpDropColumn:
			changeTable(key)
			setCol(d.columns, key, op.Column.Name, Dropped)
			d.droppedColumns[key] = append(d.droppedColumns[key], op.Column)
		case schema.OpAlterColumn:
			changeTable(key)
			if op.NewColumn != nil {
				setCol(d.columns, key, op.NewColumn.Name, Changed)
				if op.OldColumn != nil && !op.OldColumn.Type.Equal(op.NewColumn.Type) {
					if d.was[key] == nil {
						d.was[key] = map[string]string{}
					}
					d.was[key][op.NewColumn.Name] = op.OldColumn.Type.String()
				}
			}
		case schema.OpAddForeignKey:
			changeTable(key)
			if op.ForeignKey != nil {
				setCol(d.fks, key, op.ForeignKey.Name, Added)
			}
		case schema.OpDropForeignKey:
			changeTable(key)
			if op.ForeignKey != nil {
				setCol(d.fks, key, op.ForeignKey.Name, Dropped)
				d.droppedFKs[key] = append(d.droppedFKs[key], op.ForeignKey)
			}
		case schema.OpCreateView, schema.OpReplaceView:
			if op.View != nil {
				st := Added
				if op.Rebuild || op.Type == schema.OpReplaceView {
					st = Changed
				}
				vk := objKey(op.View.SchemaName, op.View.Name)
				if d.views[vk] == Dropped {
					st = Changed // dropped and created again, e.g. as a materialized view
				}
				d.views[vk] = st
			}
		case schema.OpDropView:
			if op.View != nil {
				vk := objKey(op.View.SchemaName, op.View.Name)
				if op.Rebuild || d.views[vk] == Added {
					d.views[vk] = Changed
				} else {
					d.views[vk] = Dropped
					d.droppedViews = append(d.droppedViews, op.View)
				}
			}
		case schema.OpCreateEnum, schema.OpAlterEnum, schema.OpDropEnum:
			if op.Enum != nil {
				ek := objKey(op.Enum.SchemaName, op.Enum.Name)
				switch op.Type {
				case schema.OpCreateEnum:
					d.enums[ek] = Added
				case schema.OpAlterEnum:
					d.enums[ek] = Changed
				default:
					d.enums[ek] = Dropped
					d.droppedEnums = append(d.droppedEnums, op.Enum)
				}
			}
		case schema.OpAddIndex, schema.OpDropIndex:
			if op.View != nil {
				vk := objKey(op.View.SchemaName, op.View.Name)
				if d.views[vk] == Unchanged {
					d.views[vk] = Changed
				}
			} else {
				changeTable(key)
			}
		case schema.OpAddCheck, schema.OpDropCheck, schema.OpAddPrimaryKey, schema.OpDropPrimaryKey, schema.OpAlterTable:
			changeTable(key)
		}
	}
	return d
}

// filter decides which objects a diagram shows.
type filter struct {
	opts    Options
	schemas map[string]bool
}

func (f filter) schemaShown(schemaName string) bool {
	return len(f.schemas) == 0 || f.schemas[orPublic(schemaName)]
}

// shown reports whether the table or view schemaName.name passes the filters.
func (f filter) shown(schemaName, name string) bool {
	if !f.schemaShown(schemaName) {
		return false
	}
	qualified := orPublic(schemaName) + "." + name
	matches := func(patterns []string) bool {
		for _, p := range patterns {
			if ok, _ := path.Match(p, name); ok {
				return true
			}
			if ok, _ := path.Match(p, qualified); ok {
				return true
			}
		}
		return false
	}
	if len(f.opts.Tables) > 0 && !matches(f.opts.Tables) {
		return false
	}
	return !matches(f.opts.Exclude)
}

func build(s *schema.Schema, c *changes, opts Options) *Diagram {
	mysql := s.Database.Type == "mysql"
	f := filter{opts: opts, schemas: map[string]bool{}}
	for _, name := range opts.Schemas {
		if mysql && name == opts.DatabaseName {
			// MySQL introspection reads the connected database as public.
			name = "public"
		}
		f.schemas[orPublic(name)] = true
	}
	var ds *diffState
	if c != nil {
		ds = newDiffState(c)
	}
	dg := &Diagram{Diff: c != nil}

	// Tables, with the dropped ones of a plan.
	tables := append([]*schema.Table{}, s.Tables...)
	if ds != nil {
		tables = append(tables, ds.droppedTables...)
	}
	nodeOf := map[string]*Node{} // tables and views, by objKey
	tableOf := map[*Node]*schema.Table{}
	for _, t := range tables {
		if !f.shown(t.SchemaName, t.Name) {
			continue
		}
		key := objKey(t.SchemaName, t.Name)
		if _, dup := nodeOf[key]; dup {
			continue
		}
		n := &Node{Kind: KindTable, Schema: orPublic(t.SchemaName), Name: t.Name}
		if ds != nil {
			n.Status = ds.tables[key]
		}
		pk := pkSet(t)
		fkCols := map[string]bool{}
		for _, fk := range t.ForeignKeys {
			for _, col := range fk.Columns {
				fkCols[col] = true
			}
		}
		uk := uniqueColumns(t)
		addRow := func(col *schema.Column, st Status) {
			r := &Row{Name: col.Name, Type: col.Type.String(), PK: pk[col.Name], FK: fkCols[col.Name], UK: uk[col.Name] && !pk[col.Name],
				NotNull: col.NotNull || pk[col.Name], Status: st}
			if ds != nil && st == Changed {
				r.Was = ds.was[key][col.Name]
			}
			n.Rows = append(n.Rows, r)
		}
		for _, col := range t.Columns {
			st := Unchanged
			if ds != nil && n.Status != Dropped && n.Status != Added {
				st = ds.columns[key][col.Name]
				if st == Dropped {
					st = Changed // dropped and added again
				}
			}
			addRow(col, st)
		}
		if ds != nil && n.Status != Dropped {
			for _, col := range ds.droppedColumns[key] {
				if column(t, col.Name) == nil {
					addRow(col, Dropped)
				}
			}
		}
		nodeOf[key] = n
		tableOf[n] = t
		dg.Nodes = append(dg.Nodes, n)
	}

	// Views, with the dropped ones of a plan.
	viewOf := map[*Node]*schema.View{}
	if opts.Views {
		views := append([]*schema.View{}, s.Views...)
		if ds != nil {
			views = append(views, ds.droppedViews...)
		}
		for _, v := range views {
			key := objKey(v.SchemaName, v.Name)
			if _, dup := nodeOf[key]; dup || !f.shown(v.SchemaName, v.Name) {
				continue
			}
			n := &Node{Kind: KindView, Schema: orPublic(v.SchemaName), Name: v.Name}
			if v.Materialized {
				n.Kind = KindMaterializedView
			}
			if ds != nil {
				n.Status = ds.views[key]
			}
			for _, col := range v.Columns {
				n.Rows = append(n.Rows, &Row{Name: col.Name, Type: col.Type})
			}
			nodeOf[key] = n
			viewOf[n] = v
			dg.Nodes = append(dg.Nodes, n)
		}
	}

	// Enums: those a shown table uses, and with the filters, those no table uses.
	enumOf := map[string]*Node{}
	if opts.Enums {
		enums := append([]*schema.Enum{}, s.Enums...)
		if ds != nil {
			enums = append(enums, ds.droppedEnums...)
		}
		used, usedByShown := map[string]bool{}, map[string]bool{}
		for _, t := range tables {
			for _, col := range t.Columns {
				if name, ok := col.Type.EnumName(); ok {
					k := objKey(col.Type.EnumSchema, name)
					used[k] = true
					if nodeOf[objKey(t.SchemaName, t.Name)] != nil {
						usedByShown[k] = true
					}
				}
			}
		}
		for _, e := range enums {
			key := objKey(e.SchemaName, e.Name)
			if enumOf[key] != nil {
				continue
			}
			if !(usedByShown[key] || (!used[key] && f.shown(e.SchemaName, e.Name))) || !f.schemaShown(e.SchemaName) {
				continue
			}
			n := &Node{Kind: KindEnum, Schema: orPublic(e.SchemaName), Name: e.Name}
			if ds != nil {
				n.Status = ds.enums[key]
			}
			for _, v := range e.Values {
				n.Rows = append(n.Rows, &Row{Name: v})
			}
			enumOf[key] = n
			dg.Nodes = append(dg.Nodes, n)
		}
	}

	if opts.Columns == ColumnsNone {
		for _, n := range dg.Nodes {
			n.Rows = nil
		}
	} else if opts.Columns == ColumnsKeys {
		for _, n := range dg.Nodes {
			if n.Kind != KindTable {
				n.Rows = nil
				continue
			}
			var rows []*Row
			for _, r := range n.Rows {
				if r.PK || r.FK || r.UK {
					rows = append(rows, r)
				}
			}
			n.Rows = rows
		}
	}

	sort.SliceStable(dg.Nodes, func(i, j int) bool {
		a, b := dg.Nodes[i], dg.Nodes[j]
		if a.Schema != b.Schema {
			return a.Schema < b.Schema
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Kind < b.Kind
	})
	schemas := map[string]bool{}
	for _, n := range dg.Nodes {
		schemas[n.Schema] = true
	}
	dg.MultiSchema = len(schemas) > 1
	ids := newAllocator()
	for _, n := range dg.Nodes {
		n.SchemaLabel = n.Schema
		if mysql && n.Schema == "public" && opts.DatabaseName != "" {
			n.SchemaLabel = opts.DatabaseName
		}
		n.Label = n.Name
		if dg.MultiSchema {
			n.Label = n.SchemaLabel + "." + n.Name
		}
		n.ID = ids.id(n.Schema, n.Name, dg.MultiSchema)
	}

	// Foreign keys.
	for n, t := range tableOf {
		fks := t.ForeignKeys
		var fkStatus map[string]Status
		if ds != nil {
			fkStatus = ds.fks[objKey(t.SchemaName, t.Name)]
			if n.Status != Dropped {
				for _, fk := range ds.droppedFKs[objKey(t.SchemaName, t.Name)] {
					if !hasForeignKey(t, fk.Name) {
						fks = append(fks, fk)
					}
				}
			}
		}
		for _, fk := range fks {
			refSchema := schema.RefSchema(t, fk)
			if mysql && refSchema == opts.DatabaseName {
				// A table of another database read from MySQL names the connected one.
				refSchema = "public"
			}
			parent := nodeOf[objKey(refSchema, fk.References)]
			if parent == nil || parent.Kind != KindTable {
				continue
			}
			e := &Edge{Kind: EdgeForeignKey, From: n, To: parent, Columns: fk.Columns}
			e.FromRow = rowIndex(n, first(fk.Columns))
			e.ToRow = rowIndex(parent, first(fk.RefColumns))
			e.ParentOptional, e.ChildUnique, e.Identifying = cardinality(t, fk.Columns)
			switch {
			case n.Status == Dropped || parent.Status == Dropped:
				e.Status = Dropped
			case n.Status == Added:
				e.Status = Added
			case fkStatus != nil:
				e.Status = fkStatus[fk.Name]
				if e.Status == Dropped && hasForeignKey(t, fk.Name) {
					e.Status = Changed
				}
			}
			dg.Edges = append(dg.Edges, e)
		}
		// Enum columns.
		for _, col := range t.Columns {
			name, ok := col.Type.EnumName()
			if !ok {
				continue
			}
			en := enumOf[objKey(col.Type.EnumSchema, name)]
			if en == nil {
				continue
			}
			e := &Edge{Kind: EdgeEnum, From: n, To: en, Columns: []string{col.Name}, FromRow: rowIndex(n, col.Name), ToRow: -1}
			e.ParentOptional, e.ChildUnique, _ = cardinality(t, []string{col.Name})
			if n.Status == Dropped || en.Status == Dropped {
				e.Status = Dropped
			} else if n.Status == Added {
				e.Status = Added
			}
			dg.Edges = append(dg.Edges, e)
		}
	}

	// What the views read.
	if len(viewOf) > 0 {
		d := schema.DialectOf(s.Database.Type, "")
		relations := map[string][]*Node{} // tables and views by name
		for _, n := range dg.Nodes {
			if n.Kind != KindEnum {
				relations[n.Name] = append(relations[n.Name], n)
			}
		}
		for n, v := range viewOf {
			for _, used := range viewReads(d, v, relations) {
				if used == n {
					continue
				}
				e := &Edge{Kind: EdgeViewUses, From: n, To: used, FromRow: -1, ToRow: -1}
				if n.Status == Dropped || used.Status == Dropped {
					e.Status = Dropped
				} else if n.Status == Added {
					e.Status = Added
				}
				dg.Edges = append(dg.Edges, e)
			}
		}
	}

	sort.SliceStable(dg.Edges, func(i, j int) bool {
		a, b := dg.Edges[i], dg.Edges[j]
		if a.From.ID != b.From.ID {
			return a.From.ID < b.From.ID
		}
		if a.To.ID != b.To.ID {
			return a.To.ID < b.To.ID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if la, lb := strings.Join(a.Columns, "\x00"), strings.Join(b.Columns, "\x00"); la != lb {
			return la < lb
		}
		return a.Status < b.Status
	})
	return dg
}

// viewReads returns the shown tables and views view v reads: from the catalog when v
// was read from a database, else the relations its query names after FROM or JOIN. A
// name its query doesn't qualify is taken to be the only shown relation of that name,
// else the one in public (where PostgreSQL's default search_path and MySQL's current
// database look), else the one in the view's schema.
func viewReads(d schema.Dialect, v *schema.View, relations map[string][]*Node) []*Node {
	var out []*Node
	seen := map[*Node]bool{}
	add := func(n *Node) {
		if n != nil && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if v.Uses != nil {
		for _, dep := range v.Uses {
			for _, n := range relations[dep.Name] {
				if n.Schema == orPublic(dep.SchemaName) {
					add(n)
				}
			}
		}
		return out
	}
	names := make([]string, 0, len(relations))
	for name := range relations {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !schema.MentionsRelation(d, v.Definition, name) {
			continue
		}
		candidates := relations[name]
		if len(candidates) == 1 {
			add(candidates[0])
			continue
		}
		var pick *Node
		for _, want := range []string{"public", orPublic(v.SchemaName)} {
			for _, n := range candidates {
				if pick == nil && n.Schema == want {
					pick = n
				}
			}
		}
		add(pick)
	}
	return out
}

func first(cols []string) string {
	if len(cols) == 0 {
		return ""
	}
	return cols[0]
}

func rowIndex(n *Node, name string) int {
	for i, r := range n.Rows {
		if r.Name == name && r.Status != Dropped {
			return i
		}
	}
	for i, r := range n.Rows {
		if r.Name == name {
			return i
		}
	}
	return -1
}

func column(t *schema.Table, name string) *schema.Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func hasForeignKey(t *schema.Table, name string) bool {
	for _, fk := range t.ForeignKeys {
		if fk.Name == name {
			return true
		}
	}
	return false
}

func pkSet(t *schema.Table) map[string]bool {
	pk := map[string]bool{}
	for _, c := range t.PrimaryKey {
		pk[c] = true
	}
	for _, c := range t.Columns {
		if c.PrimaryKey {
			pk[c.Name] = true
		}
	}
	return pk
}

// uniqueColumns returns the columns that are unique on their own: unique columns and
// those of single-column unique indexes.
func uniqueColumns(t *schema.Table) map[string]bool {
	uk := map[string]bool{}
	for _, c := range t.Columns {
		if c.Unique {
			uk[c.Name] = true
		}
	}
	for _, idx := range t.Indexes {
		if idx.Unique && idx.Where == "" && len(idx.Columns) == 1 {
			uk[idx.Columns[0]] = true
		}
	}
	return uk
}

// cardinality returns, for columns cols of table t that reference a parent: whether a
// row can have no parent (a column is nullable), whether a parent can have only one
// row (a primary key, unique column or unique index is made of some of cols, so that
// the values of cols are unique), and whether cols are part of t's primary key.
func cardinality(t *schema.Table, cols []string) (parentOptional, childUnique, identifying bool) {
	pk := pkSet(t)
	in := map[string]bool{}
	for _, c := range cols {
		in[c] = true
		col := column(t, c)
		if col == nil || !(col.NotNull || pk[c]) {
			parentOptional = true
		}
	}
	subset := func(set []string) bool {
		if len(set) == 0 {
			return false
		}
		for _, c := range set {
			if !in[c] {
				return false
			}
		}
		return true
	}
	var pkCols []string
	for c := range pk {
		pkCols = append(pkCols, c)
	}
	childUnique = subset(pkCols)
	for c := range uniqueColumns(t) {
		if in[c] {
			childUnique = true
		}
	}
	for _, idx := range t.Indexes {
		if idx.Unique && idx.Where == "" && subset(idx.Columns) {
			childUnique = true
		}
	}
	identifying = len(cols) > 0
	for _, c := range cols {
		if !pk[c] {
			identifying = false
		}
	}
	return parentOptional, childUnique, identifying
}
