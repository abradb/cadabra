package planner

import (
	"fmt"
	"sort"
	"strings"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// routineSchemaNames returns the schemas the declared functions and procedures are in:
// the only schemas whose routines plan manages, and so reads.
func routineSchemaNames(s *schema.Schema) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, f := range s.Functions {
		if name := orPublic(f.SchemaName); !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// functionWarnings explains the plan's routine changes that a user should know about:
// a routine dropped and created again loses the privileges granted on it; a new routine
// that looks like a current one written differently; a MySQL routine created with
// another sql_mode than it has; and a MySQL function the server may refuse with binary
// logging on.
func functionWarnings(ops []schema.Operation, desired, current *schema.Schema) []string {
	dbType := desired.Database.Type
	var out []string
	declared := map[string]bool{}
	for _, f := range desired.Functions {
		declared[schema.FunctionKey(dbType, f)] = true
	}
	for _, f := range current.Functions {
		if f.BodyUnreadable && declared[schema.FunctionKey(dbType, f)] {
			out = append(out, fmt.Sprintf("the user cadabra connects as can't read the body of %s %q (it needs the "+
				"SHOW_ROUTINE privilege, or to be its definer), so plan can't tell whether the body changed, and plans no "+
				"change to it", f.Kind(), f.Label(dbType)))
		}
	}
	dropped := map[string]*schema.Function{} // by schema and name, for respellings
	for _, op := range ops {
		if op.Type == schema.OpDropFunction && !op.Rebuild {
			dropped[schema.RoutineName(op.Function)+"\x00"+op.Function.Kind()] = op.Function
		}
	}
	for _, op := range ops {
		if op.Function == nil {
			continue
		}
		f := op.Function
		label := fmt.Sprintf("%s %q", f.Kind(), f.Label(dbType))
		switch {
		case op.Type == schema.OpCreateFunction && op.Rebuild:
			out = append(out, fmt.Sprintf("%s is dropped and created again, as %s can't change it in place. Privileges "+
				"granted on it (GRANT EXECUTE) are dropped with it, and cadabra doesn't manage them: grant them again "+
				"after applying", label, databaseLabel(dbType)))
		case op.Type == schema.OpCreateFunction && dbType != "mysql":
			if old := dropped[schema.RoutineName(f)+"\x00"+f.Kind()]; old != nil && len(old.IdentityTypes()) == len(f.IdentityTypes()) {
				out = append(out, fmt.Sprintf("%s is created, and %s %q dropped: the argument types differ (%s and %s). If it "+
					"is the same %s with the types written differently, write them as cadabra inspect prints them, or "+
					"every plan drops and creates it", label, old.Kind(), old.Label(dbType),
					strings.Join(f.IdentityTypes(), ", "), strings.Join(old.IdentityTypes(), ", "), f.Kind()))
			}
		}
		if op.Type == schema.OpDropFunction && !op.Rebuild {
			out = append(out, fmt.Sprintf("%s is dropped, with the privileges granted on it", label))
		}
		if dbType == "mysql" && op.Type == schema.OpCreateFunction {
			if old := op.OldFunction; old != nil && old.SQLMode != "" && current.SQLMode != "" && old.SQLMode != current.SQLMode {
				out = append(out, fmt.Sprintf("%s was created with sql_mode %s, and is created again with the sql_mode of "+
					"cadabra's connection, %s, which can change how its body runs", label, old.SQLMode, current.SQLMode))
			}
			if current.UnsafeFunctionsRefused && !f.Procedure && !f.Deterministic &&
				f.DataAccess != "no sql" && f.DataAccess != "reads sql data" {
				out = append(out, fmt.Sprintf("%s declares neither deterministic = true nor data_access = \"no sql\" or "+
					"\"reads sql data\", and the server logs changes in its binary log without "+
					"log_bin_trust_function_creators, so MySQL refuses to create it. Declare what the function does, if "+
					"that is true of it, or ask the server's administrator", label))
			}
		}
	}
	return out
}

func databaseLabel(dbType string) string {
	if dbType == "mysql" {
		return "MySQL"
	}
	return "PostgreSQL"
}

// checkFunctionDrops refuses a plan that drops a function (for good, or to create it
// again) that other objects still use, apart from those the plan drops itself: the
// triggers and views it drops and creates again around the function, and the tables,
// columns and functions it drops. cadabra never drops a function with CASCADE, so
// PostgreSQL would refuse it at apply. It runs catalog queries only.
func checkFunctionDrops(ops []schema.Operation, r provider.FunctionReader) error {
	dropped := map[string]bool{}
	for _, op := range ops {
		switch op.Type {
		case schema.OpDropTable:
			dropped["rel\x00"+orPublic(op.SchemaName)+"\x00"+op.Table] = true
		case schema.OpDropView:
			dropped["rel\x00"+orPublic(op.SchemaName)+"\x00"+op.View.Name] = true
		case schema.OpDropColumn:
			if !op.Rebuild {
				dropped["col\x00"+orPublic(op.SchemaName)+"\x00"+op.Table+"\x00"+op.Column.Name] = true
			}
		case schema.OpDropFunction:
			dropped["fn\x00"+schema.RoutineName(op.Function)] = true
		case schema.OpDropTrigger:
			dropped["trg\x00"+orPublic(op.SchemaName)+"\x00"+op.Table+"\x00"+op.Trigger.Name] = true
		}
	}
	var problems []string
	for _, op := range ops {
		if op.Type != schema.OpDropFunction || op.Function.IdentityArgs == "" && op.Function.Owner == "" {
			continue // not read from the database
		}
		deps, err := r.FunctionDependents(op.Function)
		if err != nil {
			return fmt.Errorf("could not check what uses %s %q, which the plan drops: %w", op.Function.Kind(),
				op.Function.Label("postgres"), err)
		}
		var uses []string
		for _, d := range deps {
			switch {
			case d.Function != "" && dropped["fn\x00"+d.Function]:
			case d.Trigger != "" && dropped["trg\x00"+d.SchemaName+"\x00"+d.Relation+"\x00"+d.Trigger]:
			case d.Relation != "" && dropped["rel\x00"+d.SchemaName+"\x00"+d.Relation]:
			case d.Column != "" && dropped["col\x00"+d.SchemaName+"\x00"+d.Relation+"\x00"+d.Column]:
			default:
				uses = append(uses, d.Description)
			}
		}
		if len(uses) > 0 {
			what := "dropped"
			if op.Rebuild {
				what = "dropped and created again, as PostgreSQL can't change it in place,"
			}
			problems = append(problems, fmt.Sprintf("%s %q is %s but these use it: %s", op.Function.Kind(),
				op.Function.Label("postgres"), what, strings.Join(uses, ", ")))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s.\ncadabra never drops a function with CASCADE, which would drop them too, and drops and "+
			"creates again around it only the triggers and views your files declare. Change or drop them first, or "+
			"change the function so that it can be replaced in place (the same result type and argument names)",
			strings.Join(problems, ".\n"))
	}
	return nil
}

// routinePrivilegeChanges describes the routine changes that change whose privileges a
// routine runs with: a new SECURITY; on MySQL a routine created again whose definer
// isn't known (from a state file written before cadabra recorded it), which MySQL
// replaces with the user cadabra connects as; and on PostgreSQL a SECURITY DEFINER
// function created again, which the user cadabra connects as then owns.
func routinePrivilegeChanges(ops []schema.Operation, dbType, user string) []string {
	var out []string
	// A PostgreSQL routine whose argument types change is dropped and a new one created,
	// as with a respelling (see functionWarnings). If the dropped one was SECURITY
	// DEFINER owned by another role, the new one runs with the privileges of the user
	// cadabra connects as instead.
	dropped := map[string]*schema.Function{}
	for _, op := range ops {
		if op.Type == schema.OpDropFunction && !op.Rebuild {
			dropped[schema.RoutineName(op.Function)+"\x00"+op.Function.Kind()] = op.Function
		}
	}
	for _, op := range ops {
		f := op.Function
		if dbType == "mysql" || op.Type != schema.OpCreateFunction || op.Rebuild || f == nil {
			continue
		}
		old := dropped[schema.RoutineName(f)+"\x00"+f.Kind()]
		if old == nil || schema.RoutineSecurity(dbType, old) != "definer" || schema.RoutineSecurity(dbType, f) != "definer" ||
			old.Owner == "" || user == "" || old.Owner == user {
			continue
		}
		out = append(out, fmt.Sprintf("replaces SECURITY DEFINER %s %q, owned by %s, with %q, which the user cadabra "+
			"connects as, %s, owns, so it runs with that user's privileges. Change its owner with ALTER %s ... OWNER TO "+
			"after applying", f.Kind(), old.Label(dbType), old.Owner, f.Label(dbType), user, strings.ToUpper(f.Kind())))
	}
	for _, op := range ops {
		f, old := op.Function, op.OldFunction
		if f == nil || old == nil || (op.Type != schema.OpCreateFunction && op.Type != schema.OpReplaceFunction) {
			continue
		}
		label := fmt.Sprintf("%s %q", f.Kind(), f.Label(dbType))
		if schema.RoutineSecurityChanges(dbType, f, old) {
			whose := "the user who calls it"
			if schema.RoutineSecurity(dbType, f) == "definer" {
				whose = "its definer"
				if dbType != "mysql" {
					whose = "its owner"
				}
			}
			out = append(out, fmt.Sprintf("changes the SECURITY of %s from %s to %s: it then runs with the privileges of %s",
				label, schema.RoutineSecurity(dbType, old), schema.RoutineSecurity(dbType, f), whose))
		}
		switch {
		case dbType == "mysql" && old.Definer == "":
			out = append(out, fmt.Sprintf("creates %s again, whose definer the state file doesn't record, so the user "+
				"cadabra connects as becomes its definer. Plan against the database, without --state-file, to keep it", label))
		case dbType != "mysql" && op.Rebuild && schema.RoutineSecurity(dbType, f) == "definer" && old.Owner != "" &&
			user != "" && old.Owner != user:
			out = append(out, fmt.Sprintf("creates SECURITY DEFINER %s again, so the user cadabra connects as, %s, owns it "+
				"instead of %s, and it runs with that user's privileges. Change its owner back with ALTER %s ... OWNER TO "+
				"after applying", label, user, old.Owner, strings.ToUpper(f.Kind())))
		}
	}
	return out
}

// routineDefinerWarnings says when creating a MySQL routine again keeps a definer other
// than the account cadabra connects as, which needs a privilege the account may not
// have.
func routineDefinerWarnings(ops []schema.Operation, dbType, user string) []string {
	var out []string
	for _, op := range ops {
		if dbType != "mysql" || op.Type != schema.OpCreateFunction || op.OldFunction == nil {
			continue
		}
		definer := op.OldFunction.Definer
		if definer == "" || user == "" || definer == user {
			continue
		}
		out = append(out, fmt.Sprintf("creating %s %q again keeps its definer %s, another account than the one cadabra "+
			"connects as (%s), which needs the SET_ANY_DEFINER privilege (SET_USER_ID before MySQL 8.2, or SUPER). "+
			"Without it, apply fails at that statement", op.Function.Kind(), op.Function.Label(dbType), definer, user))
	}
	return out
}

// triggerSchemaNames returns the schemas of the tables and views the declared triggers
// are on: the only schemas whose triggers plan manages, and so reads.
func triggerSchemaNames(s *schema.Schema) []string {
	names := []string{}
	for name := range schema.TriggerSchemas(s) {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// triggerOwner names the table or view of a trigger operation, e.g. table "users".
func triggerOwner(op schema.Operation) string {
	if op.TriggerOnView {
		return "view " + tableLabel(op)
	}
	return "table " + tableLabel(op)
}

// triggerWarnings explains trigger changes a user should know about: a PostgreSQL
// trigger replaced only because its WHEN condition is written differently from how the
// database stores it, which cadabra can't tell from a change, and a MySQL trigger
// created again with another sql_mode than it has.
func triggerWarnings(ops []schema.Operation, desired, current *schema.Schema) []string {
	dbType := desired.Database.Type
	d := schema.DialectOf(dbType, current.SQLMode)
	var out []string
	for _, op := range ops {
		if op.Type != schema.OpReplaceTrigger || op.OldTrigger == nil {
			continue
		}
		label := fmt.Sprintf("trigger %q of %s", op.Trigger.Name, triggerOwner(op))
		changes := schema.TriggerChanges(dbType, d, op.OldTrigger, op.Trigger)
		if len(changes) == 1 && strings.HasPrefix(changes[0], "when:") {
			out = append(out, fmt.Sprintf("the when condition of %s is written differently from how PostgreSQL stores it "+
				"(%s), so cadabra can't tell whether it changed, and plans to replace the trigger. If it is the same "+
				"condition, write it as stored, which is how cadabra inspect prints it, or every plan replaces the trigger",
				label, op.OldTrigger.When))
		}
		if dbType == "mysql" && op.OldTrigger.SQLMode != "" && current.SQLMode != "" && op.OldTrigger.SQLMode != current.SQLMode {
			out = append(out, fmt.Sprintf("%s was created with sql_mode %s, and is created again with the sql_mode of "+
				"cadabra's connection, %s, which can change how its body runs", label, op.OldTrigger.SQLMode, current.SQLMode))
		}
	}
	return out
}

// triggerPrivilegeChanges describes MySQL trigger replacements whose definer isn't known
// (from a state file written before cadabra recorded it): MySQL makes the user cadabra
// connects as the definer, whose privileges the trigger's body then runs with.
func triggerPrivilegeChanges(ops []schema.Operation, dbType string) []string {
	var out []string
	for _, op := range ops {
		if dbType != "mysql" || op.Type != schema.OpReplaceTrigger || op.OldTrigger == nil || op.OldTrigger.Definer != "" {
			continue
		}
		out = append(out, fmt.Sprintf("creates trigger %q of %s again, whose definer the state file doesn't record, so "+
			"the user cadabra connects as becomes its definer. Plan against the database, without --state-file, to keep it",
			op.Trigger.Name, triggerOwner(op)))
	}
	return out
}

// triggerDefinerWarnings says when creating a MySQL trigger again keeps a definer other
// than the account cadabra connects as.
func triggerDefinerWarnings(ops []schema.Operation, dbType, user string) []string {
	var out []string
	for _, op := range ops {
		if dbType != "mysql" || op.Type != schema.OpReplaceTrigger || op.OldTrigger == nil {
			continue
		}
		if definer := op.OldTrigger.Definer; definer != "" && user != "" && definer != user {
			out = append(out, fmt.Sprintf("replacing trigger %q of %s keeps its definer %s, another account than the one "+
				"cadabra connects as (%s), which needs the SET_ANY_DEFINER privilege (SET_USER_ID before MySQL 8.2, or "+
				"SUPER). Without it, apply fails at that statement, after the trigger is dropped", op.Trigger.Name,
				triggerOwner(op), definer, user))
		}
	}
	return out
}

// checkViewTriggers refuses a plan that drops and creates again a view with triggers
// the files don't declare on it: dropping the view drops them, and they would not be
// created again. It runs catalog queries only.
func checkViewTriggers(ops []schema.Operation, desired *schema.Schema, r provider.TriggerReader) error {
	declared := map[string]bool{}
	for _, v := range desired.Views {
		for _, t := range v.Triggers {
			declared[orPublic(v.SchemaName)+"\x00"+v.Name+"\x00"+t.Name] = true
		}
	}
	var problems []string
	for _, op := range ops {
		if op.Type != schema.OpDropView || !op.Rebuild || op.View.Materialized {
			continue
		}
		v := op.View
		names, err := r.RelationTriggers(orPublic(v.SchemaName), v.Name)
		if err != nil {
			return fmt.Errorf("could not check the triggers of view %q, which the plan drops and creates again: %w", v.Label(), err)
		}
		var lost []string
		for _, n := range names {
			if !declared[orPublic(v.SchemaName)+"\x00"+v.Name+"\x00"+n] {
				lost = append(lost, fmt.Sprintf("%q", n))
			}
		}
		if len(lost) > 0 {
			problems = append(problems, fmt.Sprintf("view %q is dropped and created again, which drops its %s %s",
				v.Label(), plural(len(lost), "trigger", "triggers"), strings.Join(lost, ", ")))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s.\nDeclare the triggers in the view's block, so that they are created again with it, or drop "+
			"them first", strings.Join(problems, ".\n"))
	}
	return nil
}
