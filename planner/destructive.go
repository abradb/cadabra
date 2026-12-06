package planner

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// destructiveChange describes how op can delete data: a dropped table or column, or a
// column type change that can lose or reject existing values. It returns "" for
// operations that keep all data, such as dropping an index or constraint.
func destructiveChange(op schema.Operation) string {
	switch op.Type {
	case schema.OpDropTable:
		return fmt.Sprintf("drops table %s and all its rows", tableLabel(op))
	case schema.OpDropColumn:
		return fmt.Sprintf("drops column %q of table %s and its data", op.Column.Name, tableLabel(op))
	case schema.OpAlterColumn:
		if !op.OldColumn.Type.Equal(op.NewColumn.Type) && !typeChangeKeepsData(op.OldColumn.Type, op.NewColumn.Type) {
			return fmt.Sprintf("changes column %q of table %s from %s to %s, which can truncate, round or reject existing values",
				op.NewColumn.Name, tableLabel(op), op.OldColumn.Type.String(), op.NewColumn.Type.String())
		}
	}
	return ""
}

// destructiveChanges lists destructiveChange for every operation that has one.
func destructiveChanges(ops []schema.Operation) []string {
	var out []string
	for _, op := range ops {
		if d := destructiveChange(op); d != "" {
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

// typeChangeKeepsData reports whether every value of type from fits in type to
// unchanged: a wider integer, float to double, a longer or unlimited varchar, text, or
// a numeric with at least as many digits on each side of the point, or a MySQL ENUM type
// that keeps all its values. Any other change, including any other change of a native
// type, is treated as one that can lose data.
func typeChangeKeepsData(from, to schema.ColumnType) bool {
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
		return len(to.Parameters) == 0
	case f == "float" && t == "double":
		return true
	case t == "text" && (f == "varchar" || f == "text" || strings.HasPrefix(f, "enum.")):
		return true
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
