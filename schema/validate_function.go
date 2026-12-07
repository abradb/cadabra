package schema

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	// settingNameRe matches a PostgreSQL setting's name, such as search_path or
	// plpgsql.extra_warnings.
	settingNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	validArgModes = map[string]bool{"": true, "out": true, "inout": true, "variadic": true}
)

// functions checks the declared functions and procedures: each declared once (on
// PostgreSQL, once per argument types), with a body, and the attributes its database
// has.
func (v *validator) functions() {
	dbType := v.s.Database.Type
	seen := map[string]*Function{}
	for _, f := range v.s.Functions {
		where := fmt.Sprintf("%s %q", f.Kind(), f.Label(dbType))
		key := FunctionKey(dbType, f)
		if other := seen[key]; other != nil {
			v.add(f.Source, "%s is declared more than once (also at %s)", where, other.Source)
			continue
		}
		seen[key] = f
		if strings.TrimSpace(f.Name) == "" {
			v.add(f.Source, "a %s needs a name", f.Kind())
		}
		if strings.TrimSpace(f.Body) == "" {
			v.add(f.Source, "%s has an empty body", where)
		}
		switch {
		case f.Security == "", f.Security == "definer", f.Security == "invoker":
		default:
			v.add(f.Source, "%s: security = %q is not valid. Use \"definer\" or \"invoker\"", where, f.Security)
		}
		names := map[string]bool{}
		for i, a := range f.Args {
			aw := fmt.Sprintf("%s: argument %d", where, i+1)
			if a.Name != "" {
				aw = fmt.Sprintf("%s: argument %q", where, a.Name)
				if names[strings.ToLower(a.Name)] {
					v.add(f.Source, "%s is declared more than once", aw)
				}
				names[strings.ToLower(a.Name)] = true
			}
			if strings.TrimSpace(a.Type) == "" {
				v.add(f.Source, "%s has no type", aw)
			}
			if strings.Contains(strings.ToLower(a.Type), "%type") || strings.Contains(strings.ToLower(f.Returns), "%type") {
				v.add(f.Source, "%s: a type copied with %%TYPE is stored as the type itself, which cadabra compares with "+
					"what you declare. Write the type itself", aw)
			}
			if !validArgModes[a.Mode] {
				v.add(f.Source, "%s: mode = %q is not valid. Use \"in\", \"out\", \"inout\" or \"variadic\"", aw, a.Mode)
			}
		}
		if v.mysql {
			v.mysqlRoutine(f, where)
		} else {
			v.postgresRoutine(f, where)
		}
	}
}

// attrSet is an attribute and whether it is declared.
type attrSet struct {
	name string
	set  bool
}

func (v *validator) mysqlRoutine(f *Function, where string) {
	if f.Language != "" && f.Language != "sql" {
		v.add(f.Source, "%s: MySQL routines are written in SQL, so language = %q is not supported. Remove it", where, f.Language)
	}
	for _, a := range []attrSet{{"volatility", f.Volatility != ""}, {"strict", f.Strict}, {"parallel", f.Parallel != ""},
		{"leakproof", f.Leakproof}, {"set", len(f.Set) > 0}} {
		if a.set {
			v.add(f.Source, "%s: %s is PostgreSQL's. Remove it: MySQL routines declare deterministic and data_access", where, a.name)
		}
	}
	switch f.DataAccess {
	case "", "no sql", "reads sql data", "modifies sql data":
	default:
		v.add(f.Source, "%s: data_access = %q is not valid. Use \"contains sql\", \"no sql\", \"reads sql data\" or "+
			"\"modifies sql data\"", where, f.DataAccess)
	}
	if !f.Procedure && strings.TrimSpace(f.Returns) == "" {
		v.add(f.Source, "%s needs returns, its result type", where)
	}
	for i, a := range f.Args {
		aw := fmt.Sprintf("%s: argument %d", where, i+1)
		if a.Name == "" {
			v.add(f.Source, "%s needs a name: MySQL routines name their arguments", aw)
		} else {
			aw = fmt.Sprintf("%s: argument %q", where, a.Name)
		}
		if a.Default != nil {
			v.add(f.Source, "%s: MySQL routine arguments have no defaults. Remove default", aw)
		}
		if a.Mode == "variadic" || (!f.Procedure && a.Mode != "") {
			v.add(f.Source, "%s: mode = %q is not supported here. MySQL function arguments are all in, and procedure "+
				"arguments are in, out or inout", aw, a.Mode)
		}
	}
}

func (v *validator) postgresRoutine(f *Function, where string) {
	switch f.Language {
	case "":
		v.add(f.Source, "%s needs language, e.g. \"plpgsql\" or \"sql\"", where)
	case "c", "internal":
		v.add(f.Source, "%s: language %q is not supported, as its body names compiled code. Create such functions "+
			"by hand, or with an extension", where, f.Language)
	}
	if f.Deterministic || f.DataAccess != "" {
		v.add(f.Source, "%s: deterministic and data_access are MySQL's. Remove them: PostgreSQL functions declare volatility", where)
	}
	switch f.Volatility {
	case "", "stable", "immutable":
	default:
		v.add(f.Source, "%s: volatility = %q is not valid. Use \"volatile\", \"stable\" or \"immutable\"", where, f.Volatility)
	}
	switch f.Parallel {
	case "", "safe", "restricted":
	default:
		v.add(f.Source, "%s: parallel = %q is not valid. Use \"unsafe\", \"restricted\" or \"safe\"", where, f.Parallel)
	}
	for _, name := range SettingNames(f.Set) {
		if !settingNameRe.MatchString(name) {
			v.add(f.Source, "%s: %q is not a setting's name", where, name)
		}
	}
	if f.Procedure {
		for _, a := range []attrSet{{"returns", f.Returns != ""}, {"volatility", f.Volatility != ""}, {"strict", f.Strict},
			{"parallel", f.Parallel != ""}, {"leakproof", f.Leakproof}} {
			if a.set {
				v.add(f.Source, "%s: a procedure has no %s. Remove it, or declare a function", where, a.name)
			}
		}
		return
	}
	if strings.TrimSpace(f.Returns) == "" && !f.HasOutArgs() {
		v.add(f.Source, "%s needs returns, its result type (or OUT arguments)", where)
	}
}

// Warnings returns what a user should know about a declared schema that is valid: a
// PostgreSQL SECURITY DEFINER function or procedure without a fixed search_path. validate
// and plan print them.
func Warnings(s *Schema) []string {
	var out []string
	for _, issue := range DefinerSearchPathIssues(s) {
		f := issue.Function
		where := fmt.Sprintf("%s %q", f.Kind(), f.Label("postgres"))
		if f.Source != "" {
			where = f.Source + ": " + where
		}
		out = append(out, fmt.Sprintf("%s is %s. %s", where, issue.Problem, issue.Fix))
	}
	return out
}

// FunctionIssue is a problem with a declared function or procedure, and how to fix it.
type FunctionIssue struct {
	Function *Function
	Problem  string // what is wrong, to follow "<function> is"
	Fix      string
}

// DefinerSearchPathIssues returns the PostgreSQL SECURITY DEFINER functions and
// procedures without a fixed search_path ending with pg_temp, through which a caller
// could make them use the caller's own objects with their owner's privileges.
func DefinerSearchPathIssues(s *Schema) []FunctionIssue {
	var out []FunctionIssue
	if s.Database.Type == "mysql" {
		return out
	}
	for _, f := range s.Functions {
		if f.Security != "definer" {
			continue
		}
		path, ok := "", false
		for name, value := range f.Set {
			if strings.EqualFold(name, "search_path") {
				path, ok = value, true
			}
		}
		elems := SplitSetting(path)
		switch {
		case !ok:
			out = append(out, FunctionIssue{Function: f,
				Problem: "SECURITY DEFINER without a fixed search_path, so a user who calls it can make it use their own " +
					"tables or functions, with its owner's privileges",
				Fix: "Add set = { search_path = \"pg_catalog, pg_temp\" } (with the schemas it needs before pg_temp), and " +
					"qualify names in its body"})
		case len(elems) == 0 || !strings.EqualFold(elems[len(elems)-1], "pg_temp"):
			out = append(out, FunctionIssue{Function: f,
				Problem: "SECURITY DEFINER and its search_path doesn't end with pg_temp. PostgreSQL then searches the " +
					"temporary schema first for tables, so a user who calls it can make it use their own",
				Fix: fmt.Sprintf("Add pg_temp last, e.g. search_path = \"%s, pg_temp\"", strings.TrimSpace(path))})
		}
	}
	return out
}
