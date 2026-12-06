package planner

import (
	"fmt"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// reconcileViews handles declared views whose query is written differently from how
// the database stores it. Databases store a view's query in their own form: PostgreSQL
// adds casts and parentheses and names every column, MySQL qualifies every name. When
// the text alone can't show that the declared query is the stored one, a provider that
// can render queries (PostgreSQL) is asked how it would store the declared one: if the
// renderings match, the view isn't changed; otherwise its rendering gives the columns
// the new query has, which decide whether PostgreSQL can replace the view in place.
//
// Where the query can't be rendered (on MySQL, where plan runs no DDL, or a query the
// renderer refuses), the view is planned to be replaced, with a warning saying how to
// write it. A query that uses something the database doesn't have yet, as when the same
// plan adds a column it uses, is a change, and its view is rebuilt, as its columns
// can't be known.
func reconcileViews(desired, current *schema.Schema, r provider.ViewRenderer) []string {
	d := schema.DialectOf(desired.Database.Type, current.SQLMode)
	dbName := desired.Database.Config["name"]
	currentViews := map[string]*schema.View{}
	for _, v := range current.Views {
		currentViews[orPublic(v.SchemaName)+"."+v.Name] = v
	}

	where := "the database"
	if desired.Database.Type == "mysql" {
		where = "MySQL"
	}
	var warnings []string
	var pending []*schema.View
	var stored []*schema.View
	var queries []string
	for _, dv := range desired.Views {
		cv := currentViews[orPublic(dv.SchemaName)+"."+dv.Name]
		if cv == nil || cv.Materialized != dv.Materialized || dv.SameDefinition(d, dbName, cv) {
			continue
		}
		if r == nil {
			warnings = append(warnings, fmt.Sprintf("the query of %s %q is written differently from how %s stores it "+
				"(%s), so cadabra can't tell whether it changed, and plans to replace the view. If it is the same query, "+
				"write it as stored, which is how cadabra inspect prints it, or every plan replaces the view",
				dv.Kind(), dv.Label(), where, cv.Definition))
			continue
		}
		pending = append(pending, dv)
		stored = append(stored, cv)
		queries = append(queries, dv.Definition)
	}
	if len(queries) == 0 {
		return warnings
	}

	renderings, err := r.RenderViews(queries)
	var unsettled []int // views whose rendering differs from the stored query
	for i, dv := range pending {
		cv := stored[i]
		var rerr error
		switch {
		case err != nil:
			rerr = err
		case renderings[i].Err != nil && renderings[i].Missing:
			continue // a change: the query uses something the plan adds
		case renderings[i].Err != nil:
			rerr = renderings[i].Err
		default:
			dv.Rendered = renderings[i].Definition
			dv.Columns = renderings[i].Columns
			if !dv.SameDefinition(d, dbName, cv) {
				unsettled = append(unsettled, i)
			}
			continue
		}
		// The query is probably the same, written in a way cadabra can't send. Replace
		// the view in place, as its columns are taken to stay.
		dv.Columns = cv.Columns
		warnings = append(warnings, fmt.Sprintf("could not ask the database whether the declared query of %s %q is the "+
			"same as the stored one written differently (%v), so the view is planned to be replaced. If it is the same, "+
			"write it as stored, which is how cadabra inspect prints it", dv.Kind(), dv.Label(), rerr))
	}
	settleRenderings(r, d, pending, stored, unsettled)
	return warnings
}

// settleRenderings compares, for declared views whose rendered query differs from the
// stored one, the renderings of the renderings. PostgreSQL doesn't always store its own
// rendering of a query unchanged: an implicit cast it leaves out can come back explicit
// (IN ('a', 'b') on a varchar column renders as = ANY (ARRAY[...]::text[]), which renders
// with a cast on each value). So the declared and the stored query are each rendered
// again, a few times, and are the same query when the renderings meet. The declared
// view's Rendered is then the stored query.
func settleRenderings(r provider.ViewRenderer, d schema.Dialect, declared, stored []*schema.View, unsettled []int) {
	same := func(a, b string) bool { return schema.ViewDefinitionsEqual(d, "", a, b) }
	type chains struct{ declared, stored []string }
	views := map[int]*chains{}
	for _, i := range unsettled {
		views[i] = &chains{declared: []string{declared[i].Rendered}, stored: []string{stored[i].Definition}}
	}
	for round := 0; round < 3 && len(views) > 0; round++ {
		var order []int
		var queries []string
		for _, i := range unsettled {
			if c := views[i]; c != nil {
				order = append(order, i)
				queries = append(queries, c.declared[len(c.declared)-1], c.stored[len(c.stored)-1])
			}
		}
		renderings, err := r.RenderViews(queries)
		if err != nil {
			return
		}
		for k, i := range order {
			c := views[i]
			rd, rs := renderings[2*k], renderings[2*k+1]
			if rd.Err != nil || rs.Err != nil {
				delete(views, i)
				continue
			}
			c.declared = append(c.declared, rd.Definition)
			c.stored = append(c.stored, rs.Definition)
			met := false
			for _, a := range c.declared {
				for _, b := range c.stored {
					met = met || same(a, b)
				}
			}
			if met {
				declared[i].Rendered = stored[i].Definition
				delete(views, i)
				continue
			}
			n := len(c.declared)
			if same(c.declared[n-1], c.declared[n-2]) && same(c.stored[n-1], c.stored[n-2]) {
				delete(views, i) // both stable and different: a change
			}
		}
	}
}
