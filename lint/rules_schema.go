package lint

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// schemaRules runs the rules about the declared schema. In plan (c.touched set), each
// finding is reported only when the plan creates or changes its object.
func (c *checker) schemaRules() {
	for _, t := range c.desired.Tables {
		c.table(t)
	}
	if c.on("security/definer-search-path") {
		for _, issue := range schema.DefinerSearchPathIssues(c.desired) {
			fn := issue.Function
			c.report(Finding{Rule: "security/definer-search-path",
				Object:  fmt.Sprintf("%s %q", fn.Kind(), fn.Label(c.dbType)),
				Message: fmt.Sprintf("This %s is %s.", fn.Kind(), issue.Problem),
				Fix:     issue.Fix + ".",
				Source:  fn.Source,
				touches: []string{"function:" + schema.FunctionKey(c.dbType, fn)},
				ignores: [][]schema.LintIgnore{fn.LintIgnores}})
		}
	}
}

func (c *checker) table(t *schema.Table) {
	k := tableKey(t.SchemaName, t.Name)
	what := "table " + quoteTable(t.SchemaName, t.Name)
	finding := func(rule, object string, touches []string, ignores ...[]schema.LintIgnore) Finding {
		return Finding{Rule: rule, Object: object, Table: tableName(t.SchemaName, t.Name), Source: t.Source,
			touches: append([]string{"table:" + k}, touches...),
			ignores: append([][]schema.LintIgnore{t.LintIgnores}, ignores...)}
	}

	if c.on("schema/no-primary-key") && len(t.PrimaryKey) == 0 {
		f := finding("schema/no-primary-key", what, []string{"pkdrop:" + k})
		if c.dbType == "mysql" {
			f.Message = "The table has no primary key. InnoDB then clusters its rows on a hidden row ID, and " +
				"replication with row-based binary logs can have to scan the table for each row it changes."
		} else {
			f.Message = "The table has no primary key, so its rows can't be told apart reliably, and logical " +
				"replication can't replicate its UPDATEs and DELETEs."
		}
		f.Fix = "Declare a primary key: primary_key = true on a column, or the table's primary_key."
		c.report(f)
	}

	if c.on("schema/missing-fk-index") && c.dbType == "postgres" {
		for _, fk := range t.ForeignKeys {
			if fkIndexed(t, fk) {
				continue
			}
			f := finding("schema/missing-fk-index", fmt.Sprintf("foreign key %q of %s", fk.Name, what),
				[]string{"fk:" + k + "." + fk.Name, "indexdrop:" + k, "pkdrop:" + k}, fk.LintIgnores)
			ref := quoteTable(schema.RefSchema(t, fk), fk.References)
			f.Message = fmt.Sprintf("No index starts with the foreign key's columns (%s). Deleting a row of %s, or "+
				"changing its key, then reads all of %s to find the rows that refer to it, and joins on the key "+
				"can't use an index.", strings.Join(fk.Columns, ", "), ref, quoteTable(t.SchemaName, t.Name))
			f.Fix = fmt.Sprintf("Add an index on its columns: index %q { columns = [%s] }.",
				"idx_"+t.Name+"_"+strings.Join(fk.Columns, "_"), quoteList(fk.Columns))
			c.report(f)
		}
	}

	notNull := map[string]bool{}
	for _, col := range t.Columns {
		notNull[col.Name] = col.NotNull || col.PrimaryKey
	}
	if c.on("schema/nullable-unique") {
		for _, col := range t.Columns {
			if !col.Unique || notNull[col.Name] {
				continue
			}
			f := finding("schema/nullable-unique", fmt.Sprintf("column %q of %s", col.Name, what),
				[]string{"column:" + k + "." + col.Name}, col.LintIgnores)
			f.Message = "The column is unique but allows NULL, and a unique constraint counts no two NULLs as the " +
				"same, so any number of rows can have none."
			f.Fix = "Set not_null = true, or ignore this rule for the column if rows may have no value."
			c.report(f)
		}
		for _, idx := range t.Indexes {
			if !idx.Unique {
				continue
			}
			var nullable []string
			for _, name := range idx.Columns {
				if !notNull[name] {
					nullable = append(nullable, name)
				}
			}
			if len(nullable) == 0 {
				continue
			}
			f := finding("schema/nullable-unique", fmt.Sprintf("index %q of %s", idx.Name, what),
				[]string{"index:" + k + "." + idx.Name}, idx.LintIgnores)
			f.Message = fmt.Sprintf("The index is unique but its columns %s allow NULL, and a unique index counts "+
				"no two NULLs as the same, so rows with a NULL in them are never duplicates.", strings.Join(nullable, ", "))
			f.Fix = "Set not_null = true on the columns, or ignore this rule for the index if that is intended."
			c.report(f)
		}
	}

	if c.on("schema/long-varchar") {
		max := atoi(c.set.option("schema/long-varchar", "max_length"))
		for _, col := range t.Columns {
			n, ok := mysqlVarcharLength(col.Type)
			if !ok || n <= max {
				continue
			}
			f := finding("schema/long-varchar", fmt.Sprintf("column %q of %s", col.Name, what),
				[]string{"column:" + k + "." + col.Name}, col.LintIgnores)
			if c.dbType == "mysql" {
				f.Message = fmt.Sprintf("The column is varchar(%d), longer than %d characters. MySQL counts a "+
					"varchar's full length against a row's 65,535 bytes, and indexes only its first 3072 bytes "+
					"(768 characters of utf8mb4).", n, max)
				f.Fix = "Use text (or mediumtext), which is stored outside the row."
			} else {
				f.Message = fmt.Sprintf("The column is varchar(%d), longer than %d characters. On PostgreSQL a long "+
					"limit has no benefit over text, and changing it later can rewrite the table.", n, max)
				f.Fix = "Use text, with a check on char_length() if the limit matters."
			}
			c.report(f)
		}
	}

	c.name("naming/table-name", t.Name, finding("naming/table-name", what, nil))
	for _, col := range t.Columns {
		object := fmt.Sprintf("column %q of %s", col.Name, what)
		c.name("naming/column-name", col.Name,
			finding("naming/column-name", object, []string{"column:" + k + "." + col.Name}, col.LintIgnores))
	}
	for _, idx := range t.Indexes {
		object := fmt.Sprintf("index %q of %s", idx.Name, what)
		c.name("naming/index-name", idx.Name,
			finding("naming/index-name", object, []string{"index:" + k + "." + idx.Name}, idx.LintIgnores))
	}
	for _, fk := range t.ForeignKeys {
		object := fmt.Sprintf("foreign key %q of %s", fk.Name, what)
		c.name("naming/fk-name", fk.Name,
			finding("naming/fk-name", object, []string{"fk:" + k + "." + fk.Name}, fk.LintIgnores))
	}
}

// name reports a name that doesn't match its naming rule's pattern.
func (c *checker) name(rule, name string, f Finding) {
	re := c.set.patterns[rule]
	if !c.on(rule) || re == nil || re.MatchString(name) {
		return
	}
	f.Message = fmt.Sprintf("The name %q doesn't match the pattern %s.", name, re.String())
	f.Fix = "Rename it to match, or change the rule's pattern in the lint block."
	c.report(f)
}

// fkIndexed reports whether an index of the table, its primary key or a unique column
// starts with a foreign key's columns, in any order, so that the database can find the
// rows that refer to a key.
func fkIndexed(t *schema.Table, fk *schema.ForeignKey) bool {
	starts := func(cols []string) bool {
		if len(cols) < len(fk.Columns) {
			return false
		}
		want := map[string]bool{}
		for _, c := range fk.Columns {
			want[c] = true
		}
		for _, c := range cols[:len(fk.Columns)] {
			if !want[c] {
				return false
			}
			delete(want, c)
		}
		return len(want) == 0
	}
	if starts(t.PrimaryKey) {
		return true
	}
	for _, idx := range t.Indexes {
		if idx.Where == "" && starts(idx.Columns) {
			return true
		}
	}
	for _, col := range t.Columns {
		if col.Unique && starts([]string{col.Name}) {
			return true
		}
	}
	return false
}

func quoteList(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(out, ", ")
}
