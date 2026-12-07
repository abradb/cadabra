package schema

import (
	"fmt"
	"math"
	"strings"
)

// Sequence is a PostgreSQL sequence. Settings left nil take PostgreSQL's defaults (see
// Settings). cadabra never restarts a sequence: changing its settings keeps its current
// value.
type Sequence struct {
	Name       string
	SchemaName string
	Type       string `json:",omitempty"` // smallint, integer or bigint; "" is bigint
	Start      *int64 `json:",omitempty"`
	Increment  *int64 `json:",omitempty"`
	MinValue   *int64 `json:",omitempty"`
	MaxValue   *int64 `json:",omitempty"`
	Cache      *int64 `json:",omitempty"`
	Cycle      bool   `json:",omitempty"`

	// OwnedBy is the column the sequence belongs to, as "table.column" of a table in
	// the sequence's schema: dropping the column or its table drops the sequence. ""
	// for none.
	OwnedBy string `json:",omitempty"`

	// Source is where the sequence is declared, e.g. "schema.cadabra:12", for messages.
	Source string `json:"-"`
}

// SequenceSettings are a sequence's settings with PostgreSQL's defaults filled in.
type SequenceSettings struct {
	Type                                 string
	Start, Increment, MinValue, MaxValue int64
	Cache                                int64
	Cycle                                bool
}

// Label returns the sequence's name, qualified with its schema when that isn't public.
func (s *Sequence) Label() string {
	return qualified(s.SchemaName, s.Name)
}

func sequenceKey(s *Sequence) string {
	return orPublic(s.SchemaName) + "." + s.Name
}

// sequenceTypes are the types a sequence can have, with their ranges.
var sequenceTypes = map[string][2]int64{
	"smallint": {math.MinInt16, math.MaxInt16},
	"integer":  {math.MinInt32, math.MaxInt32},
	"bigint":   {math.MinInt64, math.MaxInt64},
}

// NormalizeSequenceType returns a sequence type's canonical name (int is integer), and
// whether it is one a sequence can have. "" is bigint.
func NormalizeSequenceType(t string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "bigint", "int8":
		return "bigint", true
	case "integer", "int", "int4":
		return "integer", true
	case "smallint", "int2":
		return "smallint", true
	}
	return t, false
}

// Settings returns the sequence's settings with PostgreSQL's defaults for those left
// out: increment 1; for an ascending sequence a minimum of 1 and the type's maximum, for
// a descending one the type's minimum and a maximum of -1; a start at the minimum
// (ascending) or maximum (descending); and a cache of 1.
func (s *Sequence) Settings() SequenceSettings {
	typ, _ := NormalizeSequenceType(s.Type)
	limits, ok := sequenceTypes[typ]
	if !ok {
		limits = sequenceTypes["bigint"]
	}
	out := SequenceSettings{Type: typ, Increment: 1, Cache: 1, Cycle: s.Cycle}
	if s.Increment != nil {
		out.Increment = *s.Increment
	}
	if out.Increment > 0 {
		out.MinValue, out.MaxValue = 1, limits[1]
	} else {
		out.MinValue, out.MaxValue = limits[0], -1
	}
	if s.MinValue != nil {
		out.MinValue = *s.MinValue
	}
	if s.MaxValue != nil {
		out.MaxValue = *s.MaxValue
	}
	out.Start = out.MinValue
	if out.Increment < 0 {
		out.Start = out.MaxValue
	}
	if s.Start != nil {
		out.Start = *s.Start
	}
	if s.Cache != nil {
		out.Cache = *s.Cache
	}
	return out
}

// MinimalSequence returns a sequence with the settings that are PostgreSQL's defaults
// left out (nil), as inspect writes it.
func MinimalSequence(s *Sequence) *Sequence {
	out := *s
	typ, _ := NormalizeSequenceType(s.Type)
	out.Type = typ
	if typ == "bigint" {
		out.Type = ""
	}
	clear := func(field **int64, value int64) {
		if *field != nil && **field == value {
			*field = nil
		}
	}
	// Each setting's default depends on the ones before it.
	clear(&out.Increment, 1)
	defaults := (&Sequence{Type: out.Type, Increment: out.Increment}).Settings()
	clear(&out.MinValue, defaults.MinValue)
	clear(&out.MaxValue, defaults.MaxValue)
	defaults = (&Sequence{Type: out.Type, Increment: out.Increment, MinValue: out.MinValue, MaxValue: out.MaxValue}).Settings()
	clear(&out.Start, defaults.Start)
	clear(&out.Cache, 1)
	return &out
}

// SequenceChanges lists the settings that differ between current sequence old and
// declared sequence new, as "setting: old -> new".
func SequenceChanges(old, new *Sequence) []string {
	o, n := old.Settings(), new.Settings()
	var out []string
	add := func(name string, a, b any) {
		if a != b {
			out = append(out, fmt.Sprintf("%s: %v -> %v", name, a, b))
		}
	}
	add("type", o.Type, n.Type)
	add("increment", o.Increment, n.Increment)
	add("min_value", o.MinValue, n.MinValue)
	add("max_value", o.MaxValue, n.MaxValue)
	add("start", o.Start, n.Start)
	add("cache", o.Cache, n.Cache)
	add("cycle", o.Cycle, n.Cycle)
	if old.OwnedBy != new.OwnedBy {
		out = append(out, fmt.Sprintf("owned_by: %s -> %s", orNone(old.OwnedBy), orNone(new.OwnedBy)))
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// SplitOwnedBy returns the table and column of an owned_by value, "table.column".
func SplitOwnedBy(ownedBy string) (table, column string, ok bool) {
	table, column, ok = strings.Cut(ownedBy, ".")
	return table, column, ok && table != "" && column != "" && !strings.Contains(column, ".")
}

// diffSequences returns the operations that make the current sequences the declared
// ones. A sequence the files don't declare is dropped only in a schema where they
// declare at least one sequence, so files written before cadabra managed sequences
// leave the sequences a database has alone.
func diffSequences(desired, current *Schema) []Operation {
	declared := map[string]*Sequence{}
	managed := map[string]bool{}
	for _, s := range desired.Sequences {
		declared[sequenceKey(s)] = s
		managed[orPublic(s.SchemaName)] = true
	}
	currentSeqs := map[string]*Sequence{}
	for _, s := range current.Sequences {
		currentSeqs[sequenceKey(s)] = s
	}
	var ops []Operation
	for _, ds := range desired.Sequences {
		cs := currentSeqs[sequenceKey(ds)]
		switch {
		case cs == nil:
			ops = append(ops, Operation{Type: OpCreateSequence, SchemaName: ds.SchemaName, Sequence: ds})
		case len(SequenceChanges(cs, ds)) > 0:
			ops = append(ops, Operation{Type: OpAlterSequence, SchemaName: ds.SchemaName, Sequence: ds, OldSequence: cs})
		}
	}
	for _, cs := range current.Sequences {
		if declared[sequenceKey(cs)] == nil && managed[orPublic(cs.SchemaName)] {
			ops = append(ops, Operation{Type: OpDropSequence, SchemaName: cs.SchemaName, Sequence: cs})
		}
	}
	return ops
}
