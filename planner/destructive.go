package planner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// destructiveChange describes how op can delete data: a dropped table or column, or a
// column type change that can lose or reject existing values. It returns "" for
// operations that keep all data, such as dropping an index or constraint.
func destructiveChange(op schema.Operation, dbType string) string {
	switch op.Type {
	case schema.OpDropTable:
		return fmt.Sprintf("drops table %s and all its rows", tableLabel(op))
	case schema.OpDropExtension:
		return fmt.Sprintf("drops extension %q and the functions, types and other objects it installed", op.Extension.Name)
	case schema.OpDropSequence:
		return fmt.Sprintf("drops sequence %q and its current value", op.Sequence.Label())
	case schema.OpDropView:
		// A rebuilt materialized view is described by its CreateView.
		if op.View.Materialized && !op.Rebuild {
			return fmt.Sprintf("drops materialized view %q and the rows it stores", op.View.Label())
		}
	case schema.OpCreateView:
		if !op.Rebuild || !op.View.Materialized {
			return ""
		}
		if op.View.WithNoData {
			return fmt.Sprintf("drops materialized view %q and creates it again empty (with_data = false): it has no rows "+
				"until it is refreshed", op.View.Label())
		}
		return fmt.Sprintf("drops materialized view %q and creates it again, which runs its query to fill it again, "+
			"while queries that read it wait", op.View.Label())
	case schema.OpDropColumn:
		switch {
		case op.Rebuild && op.Column.Computed != nil && op.NewColumn != nil && op.NewColumn.Computed == nil:
			return fmt.Sprintf("drops virtual computed column %q of table %s and adds it back as an empty plain column, "+
				"so it stops being computed and its values are lost", op.Column.Name, tableLabel(op))
		case op.Rebuild && op.Column.Computed != nil:
			return fmt.Sprintf("drops computed column %q of table %s and adds it back to change how it is computed, "+
				"which computes its values again and rebuilds the indexes, keys and checks that use it", op.Column.Name, tableLabel(op))
		case op.Rebuild:
			return fmt.Sprintf("drops column %q of table %s and its data, to add it back as a computed column", op.Column.Name, tableLabel(op))
		}
		return fmt.Sprintf("drops column %q of table %s and its data", op.Column.Name, tableLabel(op))
	case schema.OpAlterColumn:
		if !op.OldColumn.Type.Equal(op.NewColumn.Type) && !typeChangeKeepsData(op.OldColumn.Type, op.NewColumn.Type, dbType) {
			return fmt.Sprintf("changes column %q of table %s from %s to %s, which can truncate, round or reject existing values",
				op.NewColumn.Name, tableLabel(op), op.OldColumn.Type.String(), op.NewColumn.Type.String())
		}
		// Removing ON UPDATE CURRENT_TIMESTAMP: the column stops recording changes.
		if o, n := op.OldColumn.OnUpdate, op.NewColumn.OnUpdate; o != nil && n != nil &&
			*o != schema.OnUpdateNone && *n == schema.OnUpdateNone {
			return fmt.Sprintf("removes ON UPDATE %s from column %q of table %s, so it no longer changes when its row is updated",
				*o, op.NewColumn.Name, tableLabel(op))
		}
		// A new character set converts the values, replacing characters it can't hold.
		from, to := op.OldColumn.DeclaredCharset(), op.NewColumn.DeclaredCharset()
		if from != "" && to != "" && !strings.EqualFold(from, to) {
			return fmt.Sprintf("changes the character set of column %q of table %s from %s to %s, which replaces "+
				"characters %s can't hold", op.NewColumn.Name, tableLabel(op), from, to, to)
		}
		// A new collation of the same character set keeps the values but changes how they
		// compare, so a unique index can find duplicates.
		if from, to := op.OldColumn.ActualCollation(), op.NewColumn.Collation; from != "" && to != "" && !strings.EqualFold(from, to) {
			return fmt.Sprintf("changes the collation of column %q of table %s from %s to %s, which changes how its values "+
				"compare and sort: a unique index on it can reject existing values as duplicates", op.NewColumn.Name, tableLabel(op), from, to)
		}
		// A computed column becomes a plain one in place.
		if op.OldColumn.Computed != nil && op.NewColumn.Computed == nil {
			return fmt.Sprintf("makes column %q of table %s stop being computed: it keeps its current values, "+
				"but they no longer follow the columns they were computed from", op.NewColumn.Name, tableLabel(op))
		}
		// MySQL turns a plain column into a stored computed one in place.
		if op.OldColumn.Computed == nil && op.NewColumn.Computed != nil {
			return fmt.Sprintf("makes column %q of table %s computed, which replaces its values with computed ones",
				op.NewColumn.Name, tableLabel(op))
		}
	}
	return ""
}

// destructiveChanges lists destructiveChange for every operation that has one.
func destructiveChanges(ops []schema.Operation, dbType string) []string {
	var out []string
	for _, op := range ops {
		if d := destructiveChange(op, dbType); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func tableLabel(op schema.Operation) string {
	if op.SchemaName != "" && op.SchemaName != "public" {
		return fmt.Sprintf("%q.%q", op.SchemaName, op.Table)
	}
	return fmt.Sprintf("%q", op.Table)
}

// integerRank orders the integer types by range.
var integerRank = map[string]int{
	"smallint": 1, "integer": 2, "int": 2, "serial": 2, "bigint": 3, "bigserial": 3,
}

// integerDigits is how many decimal digits each integer type's values can have.
var integerDigits = map[string]int{
	"smallint": 5, "integer": 10, "int": 10, "serial": 10, "bigint": 19, "bigserial": 19,
}

// typeChangeKeepsData reports whether every value of type from fits in type to
// unchanged: a wider integer; an integer to a numeric with enough digits before the
// point, or (up to integer) to a floating-point type that holds it exactly; float to
// double; a longer or unlimited varchar, or text; a numeric with at least as many digits
// on each side of the point; a time or timestamp with at least as many fractional
// digits; or a MySQL ENUM type that keeps all its values. Any other change, including
// any other change of a native type, is treated as one that can lose data. dbType gives
// the default precision of time types: 6 fractional digits on PostgreSQL, 0 on MySQL.
func typeChangeKeepsData(from, to schema.ColumnType, dbType string) bool {
	if fb, fp, ok := timePrecision(from, dbType, true); ok {
		tb, tp, ok := timePrecision(to, dbType, false)
		return ok && fb == tb && tp >= fp
	}
	if from.Native != nil && to.Native != nil {
		// A MySQL ENUM type that keeps every value it had.
		old, ok1 := schema.ParseInlineEnumType(*from.Native)
		new, ok2 := schema.ParseInlineEnumType(*to.Native)
		return ok1 && ok2 && subset(old, new)
	}
	if from.Native != nil || to.Native != nil {
		return false
	}
	f, t := strings.ToLower(from.Generic), strings.ToLower(to.Generic)
	switch {
	case integerRank[f] > 0 && integerRank[t] > 0:
		return integerRank[t] >= integerRank[f]
	case integerRank[f] > 0 && (t == "numeric" || t == "decimal"):
		// numeric without a precision holds any integer.
		if len(to.Parameters) == 0 {
			return true
		}
		tp, ts := numericParams(to.Parameters)
		return tp-ts >= integerDigits[f]
	case integerRank[f] > 0 && t == "double":
		// A double holds every integer up to 2^53 exactly, so not every bigint.
		return integerRank[f] <= integerRank["integer"]
	case f == "smallint" && t == "float":
		return true // a single-precision float holds every integer up to 2^24
	case f == "float" && t == "double":
		return true
	case t == "text" && (f == "varchar" || f == "text" || strings.HasPrefix(f, "enum.")):
		return true
	case f == "text" && t == "varchar":
		return len(to.Parameters) == 0 // varchar without a length is unlimited
	case f == "varchar" && t == "varchar":
		return len(to.Parameters) == 0 || (len(from.Parameters) == 1 && atLeast(to.Parameters[0], from.Parameters[0]))
	case (f == "numeric" || f == "decimal") && (t == "numeric" || t == "decimal"):
		if len(to.Parameters) == 0 {
			return true
		}
		if len(from.Parameters) == 0 {
			return false
		}
		fp, fs := numericParams(from.Parameters)
		tp, ts := numericParams(to.Parameters)
		return ts >= fs && tp-ts >= fp-fs
	}
	return false
}

var (
	// timeTypeRe matches time and timestamp types with an optional fractional precision.
	timeTypeRe = regexp.MustCompile(`^(timestamptz|timetz|timestamp|time|datetime)\s*(?:\(\s*([0-9])\s*\))?\s*(with time zone|without time zone)?$`)
)

// timePrecision returns a time or timestamp type's kind (timestamp, timestamptz, time,
// timetz or datetime) and number of fractional second digits. A type without a
// precision has the database's default: 6 on PostgreSQL and 0 on MySQL. When the
// database is unknown, the default is taken as 6 for the old type and 0 for the new
// one, so an unknown case counts as able to lose data.
func timePrecision(ct schema.ColumnType, dbType string, old bool) (string, int, bool) {
	text := ct.Generic
	if ct.Native != nil {
		text = *ct.Native
	} else if len(ct.Parameters) > 0 {
		return "", 0, false
	}
	m := timeTypeRe.FindStringSubmatch(strings.Join(strings.Fields(strings.ToLower(text)), " "))
	if m == nil {
		return "", 0, false
	}
	kind := m[1]
	switch m[3] {
	case "with time zone":
		if kind == "timestamp" || kind == "time" {
			kind += "tz"
		}
	case "without time zone":
		if kind == "timestamptz" || kind == "timetz" {
			return "", 0, false
		}
	}
	if m[2] != "" {
		p, _ := strconv.Atoi(m[2])
		return kind, p, true
	}
	switch {
	case dbType == "postgres":
		return kind, 6, true
	case dbType == "mysql":
		return kind, 0, true
	case old:
		return kind, 6, true
	}
	return kind, 0, true
}

func atLeast(a, b string) bool {
	x, err1 := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	return err1 == nil && err2 == nil && x >= y
}

// numericParams returns the precision and scale of numeric(p) or numeric(p,s).
func numericParams(params []string) (precision, scale int) {
	precision, _ = strconv.Atoi(params[0])
	if len(params) > 1 {
		scale, _ = strconv.Atoi(params[1])
	}
	return precision, scale
}

func subset(a, b []string) bool {
	in := make(map[string]bool, len(b))
	for _, v := range b {
		in[v] = true
	}
	for _, v := range a {
		if !in[v] {
			return false
		}
	}
	return true
}
