package visualize

import (
	"fmt"
	"io"
	"strings"
)

// Colours for a plan's changes, and the default ones.
const (
	colorAdded   = "#1a7f37"
	colorChanged = "#9a6700"
	colorDropped = "#cf222e"
	colorLine    = "#57606a"
	colorText    = "#24292f"
	colorMuted   = "#57606a"
	colorHeader  = "#ddf4ff"
	colorView    = "#fbefff"
	colorEnum    = "#fff8c5"
)

func statusColor(s Status, def string) string {
	switch s {
	case Added:
		return colorAdded
	case Changed:
		return colorChanged
	case Dropped:
		return colorDropped
	}
	return def
}

// statusMark is the sign a diagram puts before a changed name: + added, ~ changed and
// - dropped, as plan shows them.
func statusMark(s Status) string {
	switch s {
	case Added:
		return "+ "
	case Changed:
		return "~ "
	case Dropped:
		return "- "
	}
	return ""
}

func headerColor(k Kind) string {
	switch k {
	case KindView, KindMaterializedView:
		return colorView
	case KindEnum:
		return colorEnum
	}
	return colorHeader
}

// keysText returns the key marks of a row: PK, FK, UK and NN (not null).
func keysText(r *Row) string {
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
	if r.NotNull && !r.PK {
		keys = append(keys, "NN")
	}
	return strings.Join(keys, " ")
}

// rowType returns the type a row shows: its type, with the type before a plan changes
// it.
func rowType(r *Row) string {
	if r.Was != "" {
		return r.Was + " -> " + r.Type
	}
	return r.Type
}

// nodeTitle returns the title of a node's box: its label, with its kind for a view or
// enum.
func nodeTitle(n *Node) string {
	if n.Kind == KindTable {
		return n.Label
	}
	return n.Label + " (" + n.Kind.word() + ")"
}

// WriteDOT writes the diagram as a Graphviz DOT digraph, with each node an HTML-like
// table label whose rows are ports, and the schemas as clusters when there are several.
// IDs are the allocator's, quoted; every name is in an HTML-like label, escaped as XML
// (see xmlText).
func WriteDOT(w io.Writer, d *Diagram) error {
	var b strings.Builder
	b.WriteString("digraph schema {\n")
	b.WriteString("  graph [rankdir=LR, nodesep=0.4, ranksep=1.0, fontname=\"Helvetica\"];\n")
	b.WriteString("  node [shape=plain, fontname=\"Helvetica\", fontsize=11];\n")
	b.WriteString("  edge [fontname=\"Helvetica\", fontsize=9, color=\"" + colorLine + "\"];\n")

	clusters := 0
	for i := 0; i < len(d.Nodes); {
		j := i
		for j < len(d.Nodes) && d.Nodes[j].Schema == d.Nodes[i].Schema {
			j++
		}
		indent := "  "
		if d.MultiSchema {
			fmt.Fprintf(&b, "  subgraph %s {\n", dotID(fmt.Sprintf("cluster_%d", clusters)))
			fmt.Fprintf(&b, "    label=<<B>%s</B>>;\n    style=dashed;\n    color=\"#8c959f\";\n", xmlText(d.Nodes[i].SchemaLabel))
			clusters++
			indent = "    "
		}
		for _, n := range d.Nodes[i:j] {
			writeDOTNode(&b, indent, n)
		}
		if d.MultiSchema {
			b.WriteString("  }\n")
		}
		i = j
	}

	for _, e := range d.Edges {
		from, to := dotID(e.From.ID), dotID(e.To.ID)
		if e.FromRow >= 0 {
			from += fmt.Sprintf(":r%d", e.FromRow)
		}
		if e.ToRow >= 0 {
			to += fmt.Sprintf(":r%d", e.ToRow)
		}
		var attrs []string
		switch e.Kind {
		case EdgeViewUses:
			attrs = append(attrs, "style=dashed", "arrowhead=vee")
		default:
			tail := "crowodot"
			if e.ChildUnique {
				tail = "teeodot"
			}
			head := "teetee"
			if e.ParentOptional {
				head = "teeodot"
			}
			attrs = append(attrs, "dir=both", "arrowtail="+tail, "arrowhead="+head)
			if e.Kind == EdgeEnum {
				attrs = append(attrs, "style=dotted")
			} else if !e.Identifying {
				attrs = append(attrs, "style=dashed")
			}
		}
		if e.Status != Unchanged {
			attrs = append(attrs, fmt.Sprintf("color=%q", statusColor(e.Status, colorLine)), "penwidth=2")
		}
		fmt.Fprintf(&b, "  %s -> %s [%s];\n", from, to, strings.Join(attrs, ", "))
	}
	b.WriteString("}\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeDOTNode(b *strings.Builder, indent string, n *Node) {
	border := statusColor(n.Status, "#8c959f")
	style := ""
	if n.Kind == KindView || n.Kind == KindMaterializedView {
		style = ` STYLE="dashed"`
	}
	fmt.Fprintf(b, "%s%s [label=<\n", indent, dotID(n.ID))
	fmt.Fprintf(b, "%s  <TABLE BORDER=\"1\" CELLBORDER=\"0\" CELLSPACING=\"0\" CELLPADDING=\"4\" COLOR=\"%s\"%s>\n", indent, border, style)
	fmt.Fprintf(b, "%s  <TR><TD COLSPAN=\"3\" BGCOLOR=\"%s\">%s</TD></TR>\n", indent, headerColor(n.Kind),
		dotText(statusMark(n.Status)+nodeTitle(n), statusColor(n.Status, colorText), true, n.Status == Dropped))
	for i, r := range n.Rows {
		name := dotText(statusMark(r.Status)+r.Name, statusColor(r.Status, colorText), r.PK, r.Status == Dropped)
		if n.Kind == KindEnum {
			fmt.Fprintf(b, "%s  <TR><TD PORT=\"r%d\" ALIGN=\"LEFT\" COLSPAN=\"3\">%s</TD></TR>\n", indent, i, name)
			continue
		}
		fmt.Fprintf(b, "%s  <TR><TD PORT=\"r%d\" ALIGN=\"LEFT\">%s</TD><TD ALIGN=\"LEFT\">%s</TD><TD ALIGN=\"LEFT\">%s</TD></TR>\n",
			indent, i, name, dotText(rowType(r), colorMuted, false, false), dotText(keysText(r), colorMuted, false, false))
	}
	fmt.Fprintf(b, "%s  </TABLE>\n%s>];\n", indent, indent)
}

// dotText returns text for a cell of an HTML-like label, escaped (see xmlText), in
// color, bold and struck through as asked. Empty text gives an empty string, as
// Graphviz rejects an empty FONT, B or S element.
func dotText(text, color string, bold, strike bool) string {
	if text == "" {
		return ""
	}
	s := xmlText(text)
	if strike {
		s = "<S>" + s + "</S>"
	}
	if bold {
		s = "<B>" + s + "</B>"
	}
	return `<FONT COLOR="` + color + `">` + s + `</FONT>`
}
