// Package lint checks the changes a plan makes, and the declared schema, against rules
// for safe migrations and schema conventions: changes that lock or rewrite a table,
// changes that lose data, foreign keys without an index, names that break a convention.
//
// It works only on what it is given: the declared schema, the current schema plan read,
// and the plan's operations. It never connects to a database or runs anything on one.
package lint

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// Severity is how a rule's findings are reported.
type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
	Off     Severity = "off" // the rule doesn't run
)

// Finding is a problem one rule found with one object.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	// Object names what the finding is about, e.g. `index "idx_posts_user" of table "posts"`.
	Object string `json:"object"`
	// Table is the table the object is in or is, qualified with its schema unless it is
	// public, when there is one.
	Table   string `json:"table,omitempty"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
	// Source is where the object is declared, e.g. "schema.cadabra:12", when known.
	Source string `json:"source,omitempty"`
	// Reason is the reason of the lint_ignore block that suppressed the finding, for a
	// suppressed one.
	Reason string `json:"reason,omitempty"`

	// touches lists the objects a finding about the declared schema is about, as keys
	// (see touchedBy), so that plan reports it only when the plan creates or changes one
	// of them. nil for a finding about a planned change, which is always reported.
	touches []string
	// ignores are the lint_ignore blocks that apply: the object's own and its table's.
	ignores [][]schema.LintIgnore
}

// Result is what lint found: the findings to report, and the findings a lint_ignore
// block suppressed.
type Result struct {
	Findings   []Finding
	Suppressed []Finding
}

// Count returns the number of findings of severity s.
func (r Result) Count(s Severity) int {
	n := 0
	for _, f := range r.Findings {
		if f.Severity == s {
			n++
		}
	}
	return n
}

// ParseFailOn reads a --lint-fail-on value: "error", "warning" or "none".
func ParseFailOn(value string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "error":
		return Error, nil
	case "warning":
		return Warning, nil
	case "none", "":
		return Off, nil
	}
	return "", fmt.Errorf("invalid value %q: use error, warning or none", value)
}

// Failure returns an error when the result has findings at or above level: errors for
// Error, errors or warnings for Warning, and none for Off.
func (r Result) Failure(level Severity, flag string) error {
	errors, warnings := r.Count(Error), r.Count(Warning)
	switch {
	case level == Error && errors > 0:
		return fmt.Errorf("lint found %s (%s=error)", count(errors, "error", "errors"), flag)
	case level == Warning && errors+warnings > 0:
		return fmt.Errorf("lint found %s and %s (%s=warning)", count(errors, "error", "errors"),
			count(warnings, "warning", "warnings"), flag)
	}
	return nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Rule describes a lint rule.
type Rule struct {
	ID       string
	Default  Severity
	Database string // "postgres" or "mysql" for a rule of one database, "" for both
	// Plan marks a rule about the changes a plan makes, which needs the current schema:
	// plan reports it, validate --lint doesn't.
	Plan    bool
	Summary string
	Options map[string]Option
}

// Option is a setting of a rule other than its severity.
type Option struct {
	Default string
	Check   func(string) error
}

// Rules lists every rule, by ID. IDs are stable: a rule is never renamed.
var Rules = []Rule{
	{ID: "destructive/data-loss", Default: Warning, Plan: true,
		Summary: "the plan deletes data or can lose it, as listed under the plan's destructive changes"},
	{ID: "lock/column-type-change", Default: Warning, Plan: true,
		Summary: "a column type change that rewrites (PostgreSQL) or copies (MySQL) the table while it is locked"},
	{ID: "lock/add-column-rewrite", Default: Warning, Plan: true,
		Summary: "a new column that rewrites or copies the table, or (MySQL AUTO_INCREMENT) blocks writes while it is added"},
	{ID: "lock/set-not-null", Default: Warning, Plan: true, Database: "postgres",
		Summary: "SET NOT NULL scans the table under an ACCESS EXCLUSIVE lock, unless a CHECK (col IS NOT NULL) exists"},
	{ID: "lock/add-check", Default: Warning, Plan: true,
		Summary: "a new check on an existing table checks every row while the table is locked"},
	{ID: "lock/add-foreign-key", Default: Warning, Plan: true,
		Summary: "a new foreign key on an existing table checks every row while writes are blocked"},
	{ID: "lock/index-not-concurrent", Default: Warning, Plan: true, Database: "postgres",
		Summary: "an index, unique constraint or primary key built on an existing table without CONCURRENTLY blocks writes"},
	{ID: "lock/drop-primary-key", Default: Warning, Plan: true, Database: "mysql",
		Summary: "a primary key dropped without adding another in the same statement copies the table"},
	{ID: "safety/not-null-without-default", Default: Warning, Plan: true,
		Summary: "a NOT NULL column without a default added to an existing table"},
	{ID: "schema/missing-fk-index", Default: Warning, Database: "postgres",
		Summary: "a foreign key whose columns no index starts with"},
	{ID: "schema/no-primary-key", Default: Warning,
		Summary: "a table without a primary key"},
	{ID: "schema/nullable-unique", Default: Off,
		Summary: "a unique column or index that allows NULL, which it doesn't count as a duplicate"},
	{ID: "schema/long-varchar", Default: Off,
		Summary: "a varchar longer than max_length characters",
		Options: map[string]Option{"max_length": {Default: "1024", Check: checkPositive}}},
	{ID: "security/definer-search-path", Default: Warning, Database: "postgres",
		Summary: "a SECURITY DEFINER function or procedure without a fixed search_path ending with pg_temp"},
	{ID: "naming/table-name", Default: Off, Summary: "a table name that doesn't match pattern",
		Options: map[string]Option{"pattern": {Default: snakeCase, Check: checkPattern}}},
	{ID: "naming/column-name", Default: Off, Summary: "a column name that doesn't match pattern",
		Options: map[string]Option{"pattern": {Default: snakeCase, Check: checkPattern}}},
	{ID: "naming/index-name", Default: Off, Summary: "an index name that doesn't match pattern",
		Options: map[string]Option{"pattern": {Default: snakeCase, Check: checkPattern}}},
	{ID: "naming/fk-name", Default: Off, Summary: "a foreign key name that doesn't match pattern",
		Options: map[string]Option{"pattern": {Default: snakeCase, Check: checkPattern}}},
}

// snakeCase is the naming rules' default pattern.
const snakeCase = `^[a-z][a-z0-9_]*$`

func checkPattern(v string) error {
	// Go regular expressions (RE2) run in linear time, so a pattern from a schema file
	// can't make lint hang.
	_, err := regexp.Compile(v)
	return err
}

func checkPositive(v string) error {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fmt.Errorf("must be a positive whole number")
	}
	return nil
}

func ruleByID(id string) *Rule {
	for i := range Rules {
		if Rules[i].ID == id {
			return &Rules[i]
		}
	}
	return nil
}

// settings are the rules' severities and options after the lint block.
type settings struct {
	severity map[string]Severity
	options  map[string]map[string]string
	patterns map[string]*regexp.Regexp // compiled pattern options, by rule
}

func (s *settings) option(rule, name string) string {
	return s.options[rule][name]
}

// CheckConfig checks the lint block and the lint_ignore blocks of a declared schema:
// rule names must be known, severities error, warning or off, options known to the rule
// and valid, and each lint_ignore must give a reason.
func CheckConfig(s *schema.Schema) error {
	_, err := load(s)
	return err
}

func load(s *schema.Schema) (*settings, error) {
	set := &settings{severity: map[string]Severity{}, options: map[string]map[string]string{},
		patterns: map[string]*regexp.Regexp{}}
	for _, r := range Rules {
		set.severity[r.ID] = r.Default
		set.options[r.ID] = map[string]string{}
		for name, o := range r.Options {
			set.options[r.ID][name] = o.Default
		}
	}
	var problems []string
	add := func(source, format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if source != "" {
			msg = source + ": " + msg
		}
		problems = append(problems, msg)
	}

	if s.Lint != nil {
		seen := map[string]bool{}
		for _, rc := range s.Lint.Rules {
			source := rc.Source
			if source == "" {
				source = s.Lint.Source
			}
			r := ruleByID(rc.Name)
			if r == nil {
				add(source, "lint rule %q is not a rule cadabra knows%s", rc.Name, suggest(rc.Name))
				continue
			}
			if seen[r.ID] {
				add(source, "lint rule %q is configured twice", r.ID)
			}
			seen[r.ID] = true
			if rc.Severity != "" {
				switch sev := Severity(strings.ToLower(strings.TrimSpace(rc.Severity))); sev {
				case Error, Warning, Off:
					set.severity[r.ID] = sev
				default:
					add(source, "lint rule %q: severity = %q must be \"error\", \"warning\" or \"off\"", r.ID, rc.Severity)
				}
			}
			names := make([]string, 0, len(rc.Options))
			for name := range rc.Options {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				value := rc.Options[name]
				o, ok := r.Options[name]
				if !ok {
					add(source, "lint rule %q has no setting %q%s", r.ID, name, settingsOf(r))
					continue
				}
				if err := o.Check(value); err != nil {
					add(source, "lint rule %q: %s = %q: %v", r.ID, name, value, err)
					continue
				}
				set.options[r.ID][name] = value
			}
		}
	}
	for id, opts := range set.options {
		if p, ok := opts["pattern"]; ok {
			if re, err := regexp.Compile(p); err == nil {
				set.patterns[id] = re
			}
		}
	}

	check := func(source, what string, ignores []schema.LintIgnore) {
		for _, ig := range ignores {
			if ruleByID(ig.Rule) == nil {
				add(source, "%s: lint_ignore %q is not a rule cadabra knows%s", what, ig.Rule, suggest(ig.Rule))
			}
			if strings.TrimSpace(ig.Reason) == "" {
				add(source, "%s: lint_ignore %q needs a reason", what, ig.Rule)
			}
		}
	}
	for _, t := range s.Tables {
		what := "table " + quoteTable(t.SchemaName, t.Name)
		check(t.Source, what, t.LintIgnores)
		for _, c := range t.Columns {
			check(t.Source, fmt.Sprintf("column %q of %s", c.Name, what), c.LintIgnores)
		}
		for _, idx := range t.Indexes {
			check(t.Source, fmt.Sprintf("index %q of %s", idx.Name, what), idx.LintIgnores)
		}
		for _, fk := range t.ForeignKeys {
			check(t.Source, fmt.Sprintf("foreign key %q of %s", fk.Name, what), fk.LintIgnores)
		}
		for _, ck := range t.Checks {
			check(t.Source, fmt.Sprintf("check %q of %s", ck.Name, what), ck.LintIgnores)
		}
	}
	for _, v := range s.Views {
		check(v.Source, fmt.Sprintf("%s %q", v.Kind(), v.Label()), v.LintIgnores)
	}
	for _, f := range s.Functions {
		check(f.Source, fmt.Sprintf("%s %q", f.Kind(), f.Label(s.Database.Type)), f.LintIgnores)
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	return set, nil
}

// suggest names the known rule closest to an unknown one, or lists the rules.
func suggest(name string) string {
	base := name[strings.LastIndex(name, "/")+1:]
	for _, r := range Rules {
		if strings.HasSuffix(r.ID, "/"+base) {
			return fmt.Sprintf(". Did you mean %q?", r.ID)
		}
	}
	ids := make([]string, len(Rules))
	for i, r := range Rules {
		ids[i] = r.ID
	}
	return ". The rules are " + strings.Join(ids, ", ")
}

func settingsOf(r *Rule) string {
	if len(r.Options) == 0 {
		return ": it has only severity"
	}
	names := []string{"severity"}
	for name := range r.Options {
		names = append(names, name)
	}
	sort.Strings(names[1:])
	return ": its settings are " + strings.Join(names, ", ")
}

// checker runs the rules and collects their findings.
type checker struct {
	set     *settings
	dbType  string
	desired *schema.Schema
	tables  map[string]*schema.Table // the declared tables, by tableKey
	res     Result

	// touched holds the objects the plan creates or changes (see touchedBy). When it is
	// set, a finding about the declared schema is reported only if it is about one of
	// them.
	touched map[string]bool
}

func newChecker(set *settings, desired *schema.Schema) *checker {
	c := &checker{set: set, dbType: desired.Database.Type, desired: desired, tables: map[string]*schema.Table{}}
	for _, t := range desired.Tables {
		c.tables[tableKey(t.SchemaName, t.Name)] = t
	}
	return c
}

func (c *checker) on(rule string) bool {
	return c.set.severity[rule] != Off
}

func (c *checker) report(f Finding) {
	sev := c.set.severity[f.Rule]
	if sev == Off || sev == "" {
		return
	}
	if c.touched != nil && f.touches != nil {
		touched := false
		for _, k := range f.touches {
			touched = touched || c.touched[k]
		}
		if !touched {
			return
		}
	}
	f.Severity = sev
	for _, list := range f.ignores {
		for _, ig := range list {
			if ig.Rule == f.Rule {
				f.Reason = strings.TrimSpace(ig.Reason)
				c.res.Suppressed = append(c.res.Suppressed, f)
				return
			}
		}
	}
	c.res.Findings = append(c.res.Findings, f)
}

// CheckSchema runs the rules about the declared schema (not those about a plan's
// changes) on all of it, for validate --lint.
func CheckSchema(s *schema.Schema) (Result, error) {
	set, err := load(s)
	if err != nil {
		return Result{}, err
	}
	c := newChecker(set, s)
	c.schemaRules()
	return c.res, nil
}

// Plan is what CheckPlan lints: a plan's operations, with the declared schema (as
// planned, after the provider normalized it) and the current schema it was planned
// against.
type Plan struct {
	Desired *schema.Schema
	Current *schema.Schema
	Ops     []schema.Operation
	// Destructive describes how an operation deletes data or can lose it, or returns ""
	// (see planner.destructiveChange).
	Destructive func(schema.Operation) string
}

// CheckPlan runs the rules about a plan's changes on its operations, and the rules
// about the declared schema on the objects the plan creates or changes, for plan.
func CheckPlan(p Plan) (Result, error) {
	set, err := load(p.Desired)
	if err != nil {
		return Result{}, err
	}
	c := newChecker(set, p.Desired)
	current := p.Current
	if current == nil {
		current = &schema.Schema{}
	}
	c.planRules(p.Ops, current, p.Destructive)
	c.touched = touchedBy(p.Ops, c.dbType)
	c.schemaRules()
	return c.res, nil
}

// touchedBy returns the keys of the objects ops create or change.
func touchedBy(ops []schema.Operation, dbType string) map[string]bool {
	out := map[string]bool{}
	for _, op := range ops {
		k := tableKey(op.SchemaName, op.Table)
		switch {
		case op.Type == schema.OpCreateTable:
			out["table:"+k] = true
		case op.View != nil:
		case op.Type == schema.OpAddColumn:
			out["column:"+k+"."+op.Column.Name] = true
		case op.Type == schema.OpAlterColumn:
			out["column:"+k+"."+op.NewColumn.Name] = true
			// A column that stops being unique or the primary key loses that index.
			if op.OldColumn.Unique && !op.NewColumn.Unique {
				out["indexdrop:"+k] = true
			}
			if op.OldColumn.PrimaryKey && !op.NewColumn.PrimaryKey {
				out["pkdrop:"+k] = true
			}
		case op.Type == schema.OpDropColumn:
			out["indexdrop:"+k] = true // with the indexes on it
		case op.Type == schema.OpAddIndex:
			out["index:"+k+"."+op.Index.Name] = true
		case op.Type == schema.OpDropIndex:
			out["indexdrop:"+k] = true
		case op.Type == schema.OpAddForeignKey:
			out["fk:"+k+"."+op.ForeignKey.Name] = true
		case op.Type == schema.OpDropPrimaryKey:
			out["pkdrop:"+k] = true
		case op.Type == schema.OpCreateFunction, op.Type == schema.OpReplaceFunction:
			out["function:"+schema.FunctionKey(dbType, op.Function)] = true
		}
	}
	return out
}

func orPublic(schemaName string) string {
	if schemaName == "" {
		return "public"
	}
	return schemaName
}

func tableKey(schemaName, table string) string {
	return orPublic(schemaName) + "." + table
}

// tableName is a table's name, qualified with its schema unless it is public.
func tableName(schemaName, table string) string {
	if orPublic(schemaName) == "public" {
		return table
	}
	return schemaName + "." + table
}

// quoteTable is a table's name in quotes for messages: "users", or "app"."users".
func quoteTable(schemaName, table string) string {
	if orPublic(schemaName) == "public" {
		return fmt.Sprintf("%q", table)
	}
	return fmt.Sprintf("%q.%q", schemaName, table)
}
