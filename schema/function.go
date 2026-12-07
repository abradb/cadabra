package schema

import (
	"fmt"
	"sort"
	"strings"
)

// Function is a function or, with Procedure, a stored procedure. Its argument types,
// result type, argument defaults and body are raw SQL that cadabra writes into CREATE
// FUNCTION as declared.
//
// A PostgreSQL function is identified by its schema, name and the types of its input
// arguments (see FunctionKey), so overloads of one name are separate functions. A MySQL
// routine is identified by its schema and name, as MySQL has no overloads, and its
// functions and procedures have names of their own.
type Function struct {
	Name       string
	SchemaName string
	Procedure  bool          `json:",omitempty"`
	Args       []FunctionArg `json:",omitempty"`

	// Returns is a function's result type, e.g. "integer", "SETOF users", "trigger" or
	// "TABLE(id integer, name text)". "" for a procedure, and for a PostgreSQL function
	// whose OUT arguments give its result.
	Returns string `json:",omitempty"`

	// Language is the PostgreSQL language, e.g. "plpgsql" or "sql", lower case. MySQL
	// routines are written in SQL, and leave it "".
	Language string `json:",omitempty"`
	Body     string

	// PostgreSQL attributes, with "" and false for PostgreSQL's defaults.
	Volatility string            `json:",omitempty"` // "immutable" or "stable"; "" is volatile
	Strict     bool              `json:",omitempty"` // RETURNS NULL ON NULL INPUT
	Parallel   string            `json:",omitempty"` // "safe" or "restricted"; "" is unsafe
	Leakproof  bool              `json:",omitempty"`
	Set        map[string]string `json:",omitempty"` // configuration settings, e.g. search_path

	// Security is SECURITY DEFINER ("definer") or INVOKER ("invoker"). On PostgreSQL ""
	// is invoker, the default. On MySQL, where a routine runs with its definer's
	// privileges by default, a declared routine with "" keeps the current routine's.
	Security string `json:",omitempty"`

	// MySQL characteristics.
	Deterministic bool   `json:",omitempty"`
	DataAccess    string `json:",omitempty"` // "no sql", "reads sql data" or "modifies sql data"; "" is contains sql

	// Definer is a current MySQL routine's definer, as user@host, read from the database
	// or recorded in the state file after an apply. Replacing the routine keeps it, as
	// MySQL would otherwise make the user cadabra connects as the definer. Comment and
	// SQLMode are a current MySQL routine's comment, which a replace keeps too, and the
	// sql_mode it was created with.
	Definer string `json:",omitempty"`
	Comment string `json:",omitempty"`
	SQLMode string `json:",omitempty"`

	// Owner is a current PostgreSQL function's owner, read from the database, and
	// IdentityArgs its identity arguments as PostgreSQL writes them, for catalog lookups.
	Owner        string `json:"-"`
	IdentityArgs string `json:"-"`

	// BodyUnreadable is set for a current MySQL routine whose body the connecting user
	// can't read (it needs SHOW_ROUTINE, or to be its definer). Its body is then not
	// compared.
	BodyUnreadable bool `json:"-"`

	// Source is where the function is declared, e.g. "schema.cadabra:12", for messages.
	Source string `json:"-"`

	// LintIgnores are the lint_ignore blocks of the declaration. They are not compared.
	LintIgnores []LintIgnore `json:"-"`
}

// FunctionArg is an argument of a function or procedure.
type FunctionArg struct {
	Name    string  `json:",omitempty"` // "" for an unnamed argument (PostgreSQL)
	Mode    string  `json:",omitempty"` // "out", "inout" or "variadic"; "" is in
	Type    string  // the database's type name, raw SQL
	Default *string `json:",omitempty"` // raw SQL; nil for none
}

// Kind returns "function" or "procedure".
func (f *Function) Kind() string {
	if f.Procedure {
		return "procedure"
	}
	return "function"
}

// Input reports whether an argument is passed in a call: an IN, INOUT or VARIADIC
// argument. A procedure's OUT arguments are passed too (as NULL), and are part of its
// identity on PostgreSQL.
func (a FunctionArg) Input(procedure bool) bool {
	return a.Mode != "out" || procedure
}

// IdentityTypes returns the types that identify a PostgreSQL function among its
// overloads, as PostgreSQL writes them (see NormalizeArgType).
func (f *Function) IdentityTypes() []string {
	var out []string
	for _, a := range f.Args {
		if a.Input(f.Procedure) {
			out = append(out, NormalizeArgType("postgres", a.Type))
		}
	}
	return out
}

// HasOutArgs reports whether the function has OUT or INOUT arguments, which give a
// PostgreSQL function's result.
func (f *Function) HasOutArgs() bool {
	for _, a := range f.Args {
		if a.Mode == "out" || a.Mode == "inout" {
			return true
		}
	}
	return false
}

// Label returns the routine's name, qualified with its schema when that isn't public,
// and on PostgreSQL followed by its identity types, e.g. "app.add(integer, integer)".
func (f *Function) Label(dbType string) string {
	name := qualified(f.SchemaName, f.Name)
	if dbType == "mysql" {
		return name
	}
	return name + "(" + strings.Join(f.IdentityTypes(), ", ") + ")"
}

// FunctionKey identifies a function or procedure: on PostgreSQL by its schema, name and
// identity types, on MySQL by its schema, kind and name.
func FunctionKey(dbType string, f *Function) string {
	if dbType == "mysql" {
		return f.Kind() + ":" + orPublic(f.SchemaName) + "." + f.Name
	}
	return orPublic(f.SchemaName) + "." + f.Name + "(" + strings.Join(f.IdentityTypes(), ",") + ")"
}

// RoutineName returns the schema and name part of a function key, "schema.name".
func RoutineName(f *Function) string {
	return orPublic(f.SchemaName) + "." + f.Name
}

// pgTypeAliases maps PostgreSQL type names to the names format_type writes.
var pgTypeAliases = map[string]string{
	"int": "integer", "int4": "integer", "integer": "integer",
	"int2": "smallint", "smallint": "smallint",
	"int8": "bigint", "bigint": "bigint",
	"float4": "real", "real": "real",
	"float8": "double precision", "float": "double precision", "double precision": "double precision",
	"decimal": "numeric", "numeric": "numeric",
	"bool": "boolean", "boolean": "boolean",
	"varchar": "character varying", "character varying": "character varying", "char varying": "character varying",
	"char": "character", "character": "character", "bpchar": "character",
	"timestamp": "timestamp without time zone", "timestamp without time zone": "timestamp without time zone",
	"timestamptz": "timestamp with time zone", "timestamp with time zone": "timestamp with time zone",
	"time": "time without time zone", "time without time zone": "time without time zone",
	"timetz": "time with time zone", "time with time zone": "time with time zone",
	"varbit": "bit varying", "bit varying": "bit varying",
}

// mysqlTypeAliases maps MySQL type names to the names information_schema writes.
var mysqlTypeAliases = map[string]string{
	"integer": "int", "bool": "tinyint(1)", "boolean": "tinyint(1)", "dec": "decimal", "numeric": "decimal",
	"fixed": "decimal", "double precision": "double", "real": "double", "character varying": "varchar",
	"character": "char", "decimal": "decimal(10,0)", "char": "char(1)",
}

// NormalizeArgType returns the type of a routine's argument or result in the form the
// database's catalog writes it, for comparing: PostgreSQL's format_type (integer for
// int4, character varying for varchar, without a length or precision, which routine
// types don't keep), MySQL's information_schema (int for integer, decimal(10,0) for
// decimal). Case is ignored outside double quotes. It doesn't know other spellings,
// such as a type qualified with a schema on the search_path, which then differ.
func NormalizeArgType(dbType, t string) string {
	t = lowerOutsideDoubleQuotes(strings.Join(strings.Fields(t), " "))
	if dbType == "mysql" {
		return normalizeMySQLType(t)
	}
	array := ""
	if strings.HasSuffix(t, " array") {
		t, array = strings.TrimSuffix(t, " array"), "[]"
	}
	for {
		trimmed := strings.TrimSpace(t)
		if strings.HasSuffix(trimmed, "]") {
			if i := strings.LastIndex(trimmed, "["); i > 0 {
				t, array = trimmed[:i], "[]"
				continue
			}
		}
		break
	}
	t = strings.TrimSpace(removeParenGroups(t))
	t = strings.Join(strings.Fields(t), " ")
	t = strings.TrimPrefix(t, "pg_catalog.")
	t = strings.TrimPrefix(t, "public.")
	if strings.HasPrefix(t, "interval ") {
		t = "interval" // interval fields, like a precision, aren't kept
	}
	if alias, ok := pgTypeAliases[t]; ok {
		t = alias
	}
	return t + array
}

func normalizeMySQLType(t string) string {
	// A character set or collation isn't compared: information_schema reports it apart.
	for _, kw := range []string{" character set ", " charset ", " collate "} {
		if i := strings.Index(t, kw); i >= 0 {
			t = t[:i]
		}
	}
	t = strings.ReplaceAll(strings.ReplaceAll(t, ", ", ","), " (", "(")
	base, rest, _ := strings.Cut(t, "(")
	suffix := ""
	if rest != "" {
		inner, after, _ := strings.Cut(rest, ")")
		suffix, rest = "("+inner+")", strings.TrimSpace(after)
	} else if i := strings.Index(base, " "); i >= 0 && base != "double precision" && base != "character varying" {
		base, rest = base[:i], strings.TrimSpace(base[i+1:])
	}
	if alias, ok := mysqlTypeAliases[base]; ok && (suffix == "" || !strings.Contains(alias, "(")) {
		base = alias
	}
	switch {
	case (base == "int" || base == "bigint" || base == "smallint" || base == "mediumint") && suffix != "":
		suffix = "" // the display width, which MySQL no longer keeps
	case base == "tinyint" && suffix != "(1)":
		suffix = ""
	case base == "decimal" && suffix != "" && !strings.Contains(suffix, ","):
		suffix = strings.TrimSuffix(suffix, ")") + ",0)"
	}
	out := base + suffix
	if rest != "" {
		out += " " + rest
	}
	return out
}

// removeParenGroups removes each parenthesized group outside double quotes, such as a
// type's length.
func removeParenGroups(s string) string {
	var b strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
			continue
		case c == ')' && depth > 0:
			depth--
			continue
		}
		if depth == 0 {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func lowerOutsideDoubleQuotes(s string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			quoted = !quoted
		}
		if !quoted && c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// NormalizeReturns returns a PostgreSQL function's result type in the form
// pg_get_function_result writes it: SETOF and TABLE(...) with each column's type
// normalized, and names compared as PostgreSQL folds them.
func NormalizeReturns(dbType, r string) string {
	r = strings.TrimSpace(r)
	if dbType == "mysql" {
		return NormalizeArgType(dbType, r)
	}
	lower := strings.ToLower(r)
	switch {
	case strings.HasPrefix(lower, "setof "):
		return "setof " + NormalizeArgType(dbType, r[6:])
	case strings.HasPrefix(lower, "table") && strings.HasSuffix(r, ")") && strings.Contains(r, "("):
		inner := r[strings.Index(r, "(")+1 : len(r)-1]
		var cols []string
		for _, col := range splitTopLevelCommas(inner) {
			name, typ := splitArgName(col)
			cols = append(cols, foldName(name)+" "+NormalizeArgType(dbType, typ))
		}
		return "table(" + strings.Join(cols, ", ") + ")"
	}
	return NormalizeArgType(dbType, r)
}

// splitArgName splits "name type" into the name and the type.
func splitArgName(s string) (string, string) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			return s[:end+2], strings.TrimSpace(s[end+2:])
		}
	}
	name, typ, _ := strings.Cut(s, " ")
	return name, strings.TrimSpace(typ)
}

// foldName returns a name as PostgreSQL reads it: in double quotes as written,
// otherwise in lower case.
func foldName(name string) string {
	if strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`) && len(name) > 1 {
		return strings.ReplaceAll(name[1:len(name)-1], `""`, `"`)
	}
	return strings.ToLower(name)
}

// splitTopLevelCommas splits s at commas outside parentheses and quotes.
func splitTopLevelCommas(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" || len(out) > 0 {
		out = append(out, rest)
	}
	return out
}

// listSettings are the PostgreSQL settings whose value is a list of names, which a
// function's SET writes one string literal per name (see SplitSetting).
var listSettings = map[string]bool{
	"search_path": true, "temp_tablespaces": true, "local_preload_libraries": true,
	"session_preload_libraries": true, "shared_preload_libraries": true, "unix_socket_directories": true,
}

// IsListSetting reports whether a PostgreSQL setting's value is a list of names.
func IsListSetting(name string) bool {
	return listSettings[strings.ToLower(name)]
}

// SplitSetting returns the elements of a list setting's value, such as
// `"$user", public`, without the double quotes around a name.
func SplitSetting(value string) []string {
	var out []string
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(value); i++ {
		switch {
		case value[i] == '"':
			quoted = !quoted
		case value[i] == ',' && !quoted:
			parts = append(parts, strings.TrimSpace(value[start:i]))
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(value[start:]); rest != "" || len(parts) > 0 {
		parts = append(parts, rest)
	}
	for _, part := range parts {
		if strings.HasPrefix(part, `"`) && strings.HasSuffix(part, `"`) && len(part) > 1 {
			part = strings.ReplaceAll(part[1:len(part)-1], `""`, `"`)
		}
		out = append(out, part)
	}
	return out
}

// settingKey returns a setting's value in the form compared: a list as its elements.
func settingKey(name, value string) string {
	if IsListSetting(name) {
		return strings.Join(SplitSetting(value), "\x00")
	}
	return strings.TrimSpace(value)
}

// SettingNames returns the names of a function's settings, sorted.
func SettingNames(set map[string]string) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func settingsEqual(a, b map[string]string) bool {
	norm := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			out[strings.ToLower(k)] = settingKey(k, v)
		}
		return out
	}
	na, nb := norm(a), norm(b)
	if len(na) != len(nb) {
		return false
	}
	for k, v := range na {
		if w, ok := nb[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// SameBody reports whether two routine bodies are the same: equal apart from trailing
// whitespace, and on MySQL, which stores a body from its first token, leading
// whitespace. Databases store a body as written.
func SameBody(dbType, a, b string) bool {
	if dbType == "mysql" {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return strings.TrimRight(a, " \t\r\n") == strings.TrimRight(b, " \t\r\n")
}

// RoutineSecurity returns a routine's SECURITY as the database has it, with its
// default: invoker on PostgreSQL, definer on MySQL.
func RoutineSecurity(dbType string, f *Function) string {
	if f.Security != "" {
		return f.Security
	}
	if dbType == "mysql" {
		return "definer"
	}
	return "invoker"
}

// RoutineSecurityChanges reports whether declared routine f changes the SECURITY of
// current routine cur. A MySQL routine that declares none keeps the current one.
func RoutineSecurityChanges(dbType string, f, cur *Function) bool {
	if dbType == "mysql" && f.Security == "" {
		return false
	}
	return RoutineSecurity(dbType, f) != RoutineSecurity(dbType, cur)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// FunctionChanges lists what differs between current routine old and declared routine
// new, as "attribute: old -> new", in dialect d. Defaults are compared as expressions.
func FunctionChanges(dbType string, d Dialect, old, new *Function) []string {
	var out []string
	add := func(name, a, b string) {
		if a != b {
			out = append(out, fmt.Sprintf("%s: %s -> %s", name, a, b))
		}
	}
	if old.Procedure != new.Procedure {
		add("kind", old.Kind(), new.Kind())
	}
	if !sameArgs(dbType, d, old.Args, new.Args) {
		add("arguments", describeArgs(old.Args), describeArgs(new.Args))
	}
	if !sameReturns(dbType, old, new) {
		add("returns", orDefault(old.Returns, "(none)"), orDefault(new.Returns, "(none)"))
	}
	if dbType == "mysql" {
		add("deterministic", fmt.Sprint(old.Deterministic), fmt.Sprint(new.Deterministic))
		add("data_access", orDefault(old.DataAccess, "contains sql"), orDefault(new.DataAccess, "contains sql"))
	} else {
		add("language", strings.ToLower(old.Language), strings.ToLower(new.Language))
		add("volatility", orDefault(old.Volatility, "volatile"), orDefault(new.Volatility, "volatile"))
		add("strict", fmt.Sprint(old.Strict), fmt.Sprint(new.Strict))
		add("parallel", orDefault(old.Parallel, "unsafe"), orDefault(new.Parallel, "unsafe"))
		add("leakproof", fmt.Sprint(old.Leakproof), fmt.Sprint(new.Leakproof))
		if !settingsEqual(old.Set, new.Set) {
			add("set", describeSettings(old.Set), describeSettings(new.Set))
		}
	}
	if RoutineSecurityChanges(dbType, new, old) {
		add("security", RoutineSecurity(dbType, old), RoutineSecurity(dbType, new))
	}
	if !old.BodyUnreadable && !new.BodyUnreadable && !SameBody(dbType, old.Body, new.Body) {
		out = append(out, "body changes")
	}
	return out
}

func describeArgs(args []FunctionArg) string {
	parts := make([]string, len(args))
	for i, a := range args {
		var p []string
		if a.Mode != "" {
			p = append(p, strings.ToUpper(a.Mode))
		}
		if a.Name != "" {
			p = append(p, a.Name)
		}
		p = append(p, a.Type)
		if a.Default != nil {
			p = append(p, "DEFAULT "+*a.Default)
		}
		parts[i] = strings.Join(p, " ")
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func describeSettings(set map[string]string) string {
	if len(set) == 0 {
		return "(none)"
	}
	var parts []string
	for _, name := range SettingNames(set) {
		parts = append(parts, name+" = "+set[name])
	}
	return strings.Join(parts, ", ")
}

func sameArgs(dbType string, d Dialect, a, b []FunctionArg) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Mode != y.Mode || NormalizeArgType(dbType, x.Type) != NormalizeArgType(dbType, y.Type) {
			return false
		}
		if dbType == "mysql" {
			if !strings.EqualFold(x.Name, y.Name) {
				return false
			}
			continue
		}
		if x.Name != y.Name || (x.Default == nil) != (y.Default == nil) ||
			(x.Default != nil && !ExprEqualIn(d, *x.Default, *y.Default)) {
			return false
		}
	}
	return true
}

// sameReturns reports whether two routines have the same result. A PostgreSQL function
// with OUT arguments returns a record of them, so only whether it returns a set of them
// (SETOF record) is compared.
func sameReturns(dbType string, old, new *Function) bool {
	if dbType != "mysql" && (old.HasOutArgs() || new.HasOutArgs()) {
		return returnsSet(old.Returns) == returnsSet(new.Returns)
	}
	return NormalizeReturns(dbType, old.Returns) == NormalizeReturns(dbType, new.Returns)
}

func returnsSet(r string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), "setof ")
}

// ReplaceableInPlace reports whether PostgreSQL's CREATE OR REPLACE can turn current
// routine old into declared routine new: the same kind, the same result (and OUT
// arguments), the same names for the input arguments, and no default removed. Otherwise
// the routine is dropped and created again.
func ReplaceableInPlace(old, new *Function) bool {
	if old.Procedure != new.Procedure || len(old.Args) != len(new.Args) {
		return false
	}
	if !sameReturns("postgres", old, new) {
		return false
	}
	for i := range old.Args {
		o, n := old.Args[i], new.Args[i]
		if o.Mode != n.Mode || o.Name != n.Name {
			return false
		}
		if (o.Mode == "out" || o.Mode == "inout") && NormalizeArgType("postgres", o.Type) != NormalizeArgType("postgres", n.Type) {
			return false
		}
		if o.Default != nil && n.Default == nil {
			return false
		}
	}
	return true
}

// ManagesFunction reports whether the declared schema s manages current routine f: it
// declares a routine of f's kind (function or procedure) in f's schema, so that f is
// dropped if it isn't declared. Files written before cadabra managed functions declare
// none, and leave the database's alone.
func ManagesFunction(s *Schema, f *Function) bool {
	for _, df := range s.Functions {
		if df.Procedure == f.Procedure && orPublic(df.SchemaName) == orPublic(f.SchemaName) {
			return true
		}
	}
	return false
}

// diffFunctions returns the operations that make the current functions and procedures
// the declared ones. A changed routine is replaced in place where the database can
// (PostgreSQL's CREATE OR REPLACE), and otherwise dropped and created again (Rebuild).
// A routine whose arguments or result use a declared table's row type is created after
// the tables, and one that uses a declared view's after the views (Late).
func diffFunctions(desired, current *Schema, d Dialect) []Operation {
	dbType := desired.Database.Type
	declared := map[string]*Function{}
	for _, f := range desired.Functions {
		declared[FunctionKey(dbType, f)] = f
	}
	currentFns := map[string]*Function{}
	for _, f := range current.Functions {
		currentFns[FunctionKey(dbType, f)] = f
	}
	relations := map[string]int{}
	for _, t := range desired.Tables {
		relations[strings.ToLower(t.Name)] = LateAfterTables
		relations[strings.ToLower(orPublic(t.SchemaName)+"."+t.Name)] = LateAfterTables
	}
	for _, v := range desired.Views {
		relations[strings.ToLower(v.Name)] = LateAfterViews
		relations[strings.ToLower(orPublic(v.SchemaName)+"."+v.Name)] = LateAfterViews
	}

	var ops []Operation
	for _, df := range desired.Functions {
		cf := currentFns[FunctionKey(dbType, df)]
		late := 0
		if dbType != "mysql" {
			late = usesRowType(df, relations)
		}
		switch {
		case cf == nil:
			ops = append(ops, Operation{Type: OpCreateFunction, SchemaName: df.SchemaName, Function: df, Late: late})
		case len(FunctionChanges(dbType, d, cf, df)) == 0:
		case dbType != "mysql" && ReplaceableInPlace(cf, df):
			ops = append(ops, Operation{Type: OpReplaceFunction, SchemaName: df.SchemaName, Function: df, OldFunction: cf, Late: late})
		default:
			ops = append(ops,
				Operation{Type: OpDropFunction, SchemaName: cf.SchemaName, Function: cf, Rebuild: true},
				Operation{Type: OpCreateFunction, SchemaName: df.SchemaName, Function: df, OldFunction: cf, Rebuild: true, Late: late})
		}
	}
	for _, cf := range current.Functions {
		if declared[FunctionKey(dbType, cf)] == nil && ManagesFunction(desired, cf) {
			ops = append(ops, Operation{Type: OpDropFunction, SchemaName: cf.SchemaName, Function: cf})
		}
	}
	return ops
}

// usesRowType returns the latest of the Late values of the relations whose row types a
// routine's arguments or result use, by name, or 0 when it uses none.
func usesRowType(f *Function, relations map[string]int) int {
	types := []string{f.Returns}
	for _, a := range f.Args {
		types = append(types, a.Type)
	}
	late := 0
	for _, t := range types {
		t = strings.ToLower(strings.TrimSpace(t))
		t = strings.TrimPrefix(t, "setof ")
		t = strings.TrimSuffix(strings.TrimSpace(removeParenGroups(t)), "[]")
		if l := relations[strings.Trim(t, `"`)]; l > late {
			late = l
		}
	}
	return late
}

// CheckLateRoutines returns an error if the plan ops create a routine after the tables
// (or views) whose row types it uses, and also create something that calls it before
// then: a column default or computed expression, a check or an index predicate of a
// table, or for a routine that uses a view's row type, a view. Tables are created
// before routines that use their row types, with their defaults and checks, so these
// can't call such a routine in the same plan.
func CheckLateRoutines(dbType string, d Dialect, ops []Operation) error {
	var late []Operation
	for _, op := range ops {
		if op.Type == OpCreateFunction && op.Late > 0 {
			late = append(late, op)
		}
	}
	if len(late) == 0 {
		return nil
	}
	var problems []string
	check := func(fn Operation, where, expr string) {
		if expr != "" && CallsFunction(d, expr, orPublic(fn.Function.SchemaName), fn.Function.Name) {
			what := "tables"
			if fn.Late == LateAfterViews {
				what = "views"
			}
			problems = append(problems, fmt.Sprintf("%s %q uses the row type of one of the %s it declares, so apply creates "+
				"it after them, but %s calls it, and is created before it", fn.Function.Kind(), fn.Function.Label(dbType),
				what, where))
		}
	}
	optional := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	for _, fn := range late {
		for _, op := range ops {
			table := qualified(op.SchemaName, op.Table)
			column := func(c *Column) {
				check(fn, fmt.Sprintf("the default of column %q of table %q", c.Name, table), optional(c.Default))
				check(fn, fmt.Sprintf("computed column %q of table %q", c.Name, table), optional(c.Computed))
			}
			switch {
			case op.Type == OpCreateTable:
				for _, c := range op.TableDef.Columns {
					column(c)
				}
				for _, ck := range op.TableDef.Checks {
					check(fn, fmt.Sprintf("check %q of table %q", ck.Name, table), ck.Expr)
				}
				for _, idx := range op.TableDef.Indexes {
					check(fn, fmt.Sprintf("index %q of table %q", idx.Name, table), idx.Where)
				}
			case op.Type == OpAddColumn:
				column(op.Column)
			case op.Type == OpAlterColumn:
				column(op.NewColumn)
			case op.Type == OpAddCheck:
				check(fn, fmt.Sprintf("check %q of table %q", op.Check.Name, table), op.Check.Expr)
			case op.Type == OpAddIndex && op.View == nil:
				check(fn, fmt.Sprintf("index %q of table %q", op.Index.Name, table), op.Index.Where)
			case (op.Type == OpCreateView || op.Type == OpReplaceView) && fn.Late == LateAfterViews:
				check(fn, fmt.Sprintf("%s %q", op.View.Kind(), op.View.Label()), op.View.Definition)
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s.\nApply this in two steps: first without what calls the routine, then with it once the "+
			"routine exists", strings.Join(problems, ".\n"))
	}
	return nil
}

// CallsFunction reports whether an SQL expression or query calls function name of
// schema schemaName: the name, unqualified or qualified with that schema, followed by
// an opening parenthesis, outside string literals and comments. Unquoted names are
// compared as PostgreSQL folds them.
func CallsFunction(d Dialect, expr, schemaName, name string) bool {
	toks := sqlTokens(d, expr)
	var words []sqlToken
	for _, t := range toks {
		if t.kind != sqlComment {
			words = append(words, t)
		}
	}
	is := func(t sqlToken, want string) bool {
		switch t.kind {
		case sqlWord:
			return strings.ToLower(t.text) == want || (d.mysql() && strings.EqualFold(t.text, want))
		case sqlQuotedName:
			return t.name() == want
		}
		return false
	}
	for i, t := range words {
		if !is(t, name) || !nextIsOpenParen(words, i) {
			continue
		}
		if prevIsDot(words, i) && (i < 2 || !is(words[i-2], schemaName)) {
			continue
		}
		return true
	}
	return false
}

// CheckSkippedRoutines returns an error if a declared routine is one the database has
// but cadabra can't manage, such as a function with an SQL-standard body: creating it
// would fail, and it is never dropped or changed.
func CheckSkippedRoutines(desired, current *Schema) error {
	var problems []string
	for _, f := range desired.Functions {
		if reason, ok := current.SkippedRoutines[FunctionKey(desired.Database.Type, f)]; ok {
			problems = append(problems, fmt.Sprintf("%s: %s %q exists in the database, but cadabra can't manage it: %s",
				f.Source, f.Kind(), f.Label(desired.Database.Type), reason))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s.\nRemove the block, or change the routine by hand", strings.Join(problems, ".\n"))
	}
	return nil
}
