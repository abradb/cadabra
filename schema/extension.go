package schema

import "fmt"

// Extension is a PostgreSQL extension, such as pgcrypto. SchemaName and Version are
// compared only when declared: an extension that declares neither matches the one
// installed, wherever it is and whatever its version.
type Extension struct {
	Name       string
	SchemaName string `json:",omitempty"` // the schema its objects are in; "" when not declared
	Version    string `json:",omitempty"` // "" when not declared

	// Requires lists the extensions a current extension needs, read from the catalog,
	// so that it is dropped before them.
	Requires []string `json:"-"`

	// Source is where the extension is declared, e.g. "schema.cadabra:12", for messages.
	Source string `json:"-"`
}

// ExtensionChanges lists what differs between current extension old and declared
// extension new, as "setting: old -> new".
func ExtensionChanges(old, new *Extension) []string {
	var out []string
	if new.Version != "" && new.Version != old.Version {
		out = append(out, fmt.Sprintf("version: %s -> %s", old.Version, new.Version))
	}
	if new.SchemaName != "" && orPublic(new.SchemaName) != orPublic(old.SchemaName) {
		out = append(out, fmt.Sprintf("schema: %s -> %s", orPublic(old.SchemaName), new.SchemaName))
	}
	return out
}

// diffExtensions returns the operations that make the current extensions the declared
// ones. Extensions are installed per database, so the files manage them all once they
// declare one: an extension they don't declare is dropped only then. Files written
// before cadabra managed extensions declare none, and leave the database's alone.
func diffExtensions(desired, current *Schema) []Operation {
	declared := map[string]bool{}
	for _, e := range desired.Extensions {
		declared[e.Name] = true
	}
	currentExt := map[string]*Extension{}
	for _, e := range current.Extensions {
		currentExt[e.Name] = e
	}
	var ops []Operation
	for _, de := range desired.Extensions {
		ce := currentExt[de.Name]
		switch {
		case ce == nil:
			ops = append(ops, Operation{Type: OpCreateExtension, SchemaName: de.SchemaName, Extension: de})
		case len(ExtensionChanges(ce, de)) > 0:
			ops = append(ops, Operation{Type: OpAlterExtension, SchemaName: de.SchemaName, Extension: de, OldExtension: ce})
		}
	}
	if len(desired.Extensions) == 0 {
		return ops
	}
	// Dropped, each before the extensions it requires.
	var dropped []*Extension
	for _, ce := range current.Extensions {
		if !declared[ce.Name] {
			dropped = append(dropped, ce)
		}
	}
	asViews := make([]*View, len(dropped))
	byView := map[*View]*Extension{}
	for i, e := range dropped {
		asViews[i] = &View{Name: e.Name}
		byView[asViews[i]] = e
	}
	ordered := OrderViews(asViews, func(a, b *View) bool { return contains(byView[a].Requires, b.Name) })
	for i := len(ordered) - 1; i >= 0; i-- {
		e := byView[ordered[i]]
		ops = append(ops, Operation{Type: OpDropExtension, SchemaName: e.SchemaName, Extension: e})
	}
	return ops
}
