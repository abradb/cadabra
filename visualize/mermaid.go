package visualize

import (
	"fmt"
	"io"
	"strings"
)

// Mermaid's default limits, past which it refuses to render a diagram.
const (
	MermaidMaxText  = 50000
	MermaidMaxEdges = 500
)

// WriteMermaid writes the diagram as a Mermaid erDiagram.
//
// Every entity is written by its ID in quotes, so that no name is read as a Mermaid
// keyword (one, many, to, u, style, class, ...), with the name to show as an alias
// (ID["name"], Mermaid 10.5 and later) when it differs from the ID. Attribute types and
// names are written as Mermaid words (see mermaidWord), with a name that had to change
// shown in the attribute's comment, and all other text through mermaidText.
func WriteMermaid(w io.Writer, d *Diagram) error {
	var b strings.Builder
	b.WriteString("erDiagram\n")
	for _, n := range d.Nodes {
		// Only names go through mermaidText, which keeps no whitespace; the words added
		// to them here start with a parenthesis, so they never form a directive.
		label := mermaidText(n.Label)
		switch n.Kind {
		case KindView, KindMaterializedView, KindEnum:
			label += " (" + n.Kind.word() + ")"
		}
		if n.Status != Unchanged {
			label += " (" + n.Status.word() + ")"
		}
		b.WriteString("    " + quote(n.ID))
		if label != n.ID {
			b.WriteString("[" + quote(label) + "]")
		}
		if len(n.Rows) == 0 {
			b.WriteString("\n")
			continue
		}
		b.WriteString(" {\n")
		for _, r := range n.Rows {
			typ, name := r.Type, r.Name
			if n.Kind == KindEnum {
				typ = "value"
			}
			if typ == "" {
				typ = "unknown"
			}
			word := mermaidWord(name)
			fmt.Fprintf(&b, "        %s %s", mermaidWord(typ), word)
			var keys []string
			if r.PK {
				keys = append(keys, "PK")
			}
			if r.FK {
				keys = append(keys, "FK")
			}
			if r.UK {
				keys = append(keys, "UK")
			}
			if len(keys) > 0 {
				b.WriteString(" " + strings.Join(keys, ","))
			}
			var notes []string
			if word != name {
				notes = append(notes, "name: "+mermaidText(name))
			}
			if r.NotNull && !r.PK {
				notes = append(notes, "not null")
			}
			switch r.Status {
			case Added:
				notes = append(notes, "added")
			case Dropped:
				notes = append(notes, "dropped")
			case Changed:
				if r.Was != "" {
					notes = append(notes, "changed from "+mermaidText(r.Was))
				} else {
					notes = append(notes, "changed")
				}
			}
			if len(notes) > 0 {
				b.WriteString(" " + quote(strings.Join(notes, ", ")))
			}
			b.WriteString("\n")
		}
		b.WriteString("    }\n")
	}
	for _, e := range d.Edges {
		// PARENT <parent side><line><child side> CHILD : "label"
		parent := "||"
		if e.ParentOptional {
			parent = "|o"
		}
		child := "o{"
		if e.ChildUnique {
			child = "o|"
		}
		line := ".."
		if e.Kind == EdgeForeignKey && e.Identifying {
			line = "--"
		}
		if e.Kind == EdgeViewUses {
			parent, child = "}o", "o{"
		}
		label := "reads"
		if e.Kind != EdgeViewUses {
			cols := make([]string, len(e.Columns))
			for i, c := range e.Columns {
				cols[i] = mermaidText(c)
			}
			label = strings.Join(cols, ", ")
		}
		if e.Status != Unchanged {
			label += " (" + e.Status.word() + ")"
		}
		fmt.Fprintf(&b, "    %s %s%s%s %s : %s\n", quote(e.To.ID), parent, line, child, quote(e.From.ID), quote(label))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// quote puts s, which holds no quote, backslash or line break (it is an ID, or comes
// from mermaidText), in double quotes.
func quote(s string) string {
	return `"` + s + `"`
}
