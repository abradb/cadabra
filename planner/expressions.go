package planner

import (
	"fmt"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// reconcileExpressions handles check expressions and index predicates that are written
// differently from how the database stores them. When normalized text can't show the
// two are the same, it asks the database to render the declared one: if the renderings
// match, the declared text is replaced by the stored one, so the object isn't dropped
// and recreated (for an index, a rebuild under lock) on every apply. Otherwise it is a
// real change. If the database can't render it, the difference stays a change and a
// warning says how to write it.
func reconcileExpressions(desired, current *schema.Schema, r provider.ExprRenderer) []string {
	currentTables := map[string]*schema.Table{}
	for _, t := range current.Tables {
		currentTables[t.SchemaName+"."+t.Name] = t
	}

	var warnings []string
	for _, dt := range desired.Tables {
		ct := currentTables[dt.SchemaName+"."+dt.Name]
		if ct == nil {
			continue
		}

		var exprs []provider.Expression
		var apply []func(rendered string) bool // sets the declared text if it renders as stored
		var describe []string

		currentChecks := map[string]*schema.Check{}
		for _, c := range ct.Checks {
			currentChecks[c.Name] = c
		}
		for _, dc := range dt.Checks {
			cc := currentChecks[dc.Name]
			if cc == nil || schema.ExprEqual(dc.Expr, cc.Expr) {
				continue
			}
			dc, cc := dc, cc
			exprs = append(exprs, provider.Expression{Check: true, Expr: dc.Expr})
			apply = append(apply, func(rendered string) bool {
				if rendered == "" || !schema.ExprEqual(rendered, cc.Expr) {
					return false
				}
				dc.Expr = cc.Expr
				return true
			})
			describe = append(describe, fmt.Sprintf("check %q of table %q (as stored: %s)", dc.Name, dt.Name, cc.Expr))
		}

		currentIndexes := map[string]*schema.Index{}
		for _, idx := range ct.Indexes {
			currentIndexes[idx.Name] = idx
		}
		for _, di := range dt.Indexes {
			ci := currentIndexes[di.Name]
			// Only a predicate written differently on an otherwise identical index.
			if ci == nil || di.Where == "" || ci.Where == "" || schema.ExprEqual(di.Where, ci.Where) ||
				di.Unique != ci.Unique || fmt.Sprint(di.Columns) != fmt.Sprint(ci.Columns) {
				continue
			}
			di, ci := di, ci
			exprs = append(exprs, provider.Expression{Expr: di.Where, Columns: di.Columns})
			apply = append(apply, func(rendered string) bool {
				if rendered == "" || !schema.ExprEqual(rendered, ci.Where) {
					return false
				}
				di.Where = ci.Where
				return true
			})
			describe = append(describe, fmt.Sprintf("where of index %q of table %q (as stored: %s)", di.Name, dt.Name, ci.Where))
		}

		if len(exprs) == 0 {
			continue
		}
		renderings, err := r.RenderExpressions(ct, exprs)
		for i := range exprs {
			// The declared text is replaced only by a clean rendering that matches.
			switch {
			case err != nil:
				warnings = append(warnings, renderWarning(describe[i], err))
			case renderings[i].Err != nil:
				warnings = append(warnings, renderWarning(describe[i], renderings[i].Err))
			default:
				apply[i](renderings[i].Expr)
			}
		}
	}
	return warnings
}

func renderWarning(what string, err error) string {
	return fmt.Sprintf("could not ask the database whether the declared %s is the same expression written "+
		"differently (%v), so it is planned as a change. If it is the same, write it as stored, which is how "+
		"cadabra inspect prints it", what, err)
}
