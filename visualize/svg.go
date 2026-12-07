package visualize

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode"
)

// SVG layout, in pixels. Text is measured by rune count, as a monospace font draws it.
const (
	svgFont       = 12
	svgCharW      = 7.3 // width of a monospace character at svgFont
	svgRowH       = 20
	svgHeaderH    = 26
	svgPad        = 8  // padding inside a box
	svgColGap     = 16 // between the columns of a row
	svgLayerGap   = 90 // between layers
	svgNodeGap    = 28 // between boxes of a layer
	svgMargin     = 24
	svgFontFamily = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"
)

// textWidth estimates the width of s in the monospace font: East Asian wide characters
// take two columns.
func textWidth(s string) float64 {
	w := 0.0
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) ||
			(r >= 0xff00 && r <= 0xff60) || (r >= 0xffe0 && r <= 0xffe6) {
			w += 2
		} else {
			w++
		}
	}
	return w * svgCharW
}

// svgBox is a node placed in the SVG.
type svgBox struct {
	n                   *Node
	layer               int
	x, y, w, h          float64
	nameW, typeW, keysW float64
	title               string
	name, typ, keys     []string // the text of each row
}

// WriteSVG writes the diagram as a self-contained SVG, laid out without Graphviz: each
// table goes in a layer one to the right of the tables it references (views to the
// right of what they read, enums on the left), boxes in a layer are ordered by the
// position of what they reference, and edges are curves between the rows of the
// columns. It never writes scripts, styles, links or references to other files, and all
// text is escaped as XML (see xmlText). For a layout that avoids crossings on a large
// schema, use DOT with Graphviz: cadabra visualize --format dot | dot -Tsvg.
func WriteSVG(w io.Writer, d *Diagram) error {
	boxes := layout(d)
	width, height := 2.0*svgMargin, 2.0*svgMargin
	for _, bx := range boxes {
		width = max(width, bx.x+bx.w+svgMargin)
		height = max(height, bx.y+bx.h+svgMargin)
	}
	// Room for edges that loop out to the right of the last layer.
	width += 60

	var b strings.Builder
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%s\" height=\"%s\" viewBox=\"0 0 %s %s\" "+
		"font-family=\"%s\" font-size=\"%d\">\n", num(width), num(height), num(width), num(height), svgFontFamily, svgFont)
	b.WriteString("<title>Schema diagram</title>\n")
	fmt.Fprintf(&b, "<rect width=\"100%%\" height=\"100%%\" fill=\"#ffffff\"/>\n")

	byNode := map[*Node]*svgBox{}
	for _, bx := range boxes {
		byNode[bx.n] = bx
	}
	// Edges first, so that boxes are drawn over their ends.
	b.WriteString("<g fill=\"none\" stroke-width=\"1.2\">\n")
	for _, e := range d.Edges {
		writeSVGEdge(&b, e, byNode[e.From], byNode[e.To])
	}
	b.WriteString("</g>\n")
	for _, bx := range boxes {
		writeSVGBox(&b, bx)
	}
	b.WriteString("</svg>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// num writes a coordinate with at most one decimal, the same on every platform.
func num(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

// layout places the boxes.
func layout(d *Diagram) []*svgBox {
	parents := map[*Node][]*Node{}
	for _, e := range d.Edges {
		if e.From != e.To {
			parents[e.From] = append(parents[e.From], e.To)
		}
	}
	// A node's layer is one more than its parents', ignoring the edges that close a
	// cycle. Nodes are visited in their (sorted) order, so the result is stable.
	layer := map[*Node]int{}
	state := map[*Node]int{} // 0 new, 1 visiting, 2 done
	var visit func(n *Node) int
	visit = func(n *Node) int {
		switch state[n] {
		case 1:
			return -1 // a cycle: ignore this edge
		case 2:
			return layer[n]
		}
		state[n] = 1
		l := 0
		if n.Kind != KindEnum {
			for _, p := range parents[n] {
				if pl := visit(p); pl >= 0 && pl+1 > l {
					l = pl + 1
				}
			}
		}
		state[n] = 2
		layer[n] = l
		return l
	}
	for _, n := range d.Nodes {
		visit(n)
	}

	var boxes []*svgBox
	layers := map[int][]*svgBox{}
	maxLayer := 0
	for _, n := range d.Nodes {
		bx := measure(n)
		bx.layer = layer[n]
		layers[bx.layer] = append(layers[bx.layer], bx)
		maxLayer = max(maxLayer, bx.layer)
		boxes = append(boxes, bx)
	}

	// Order each layer by where its boxes' parents are, then by node order.
	pos := map[*Node]float64{}
	order := map[*Node]int{}
	for i, n := range d.Nodes {
		order[n] = i
	}
	x := float64(svgMargin)
	for l := 0; l <= maxLayer; l++ {
		lb := layers[l]
		key := map[*svgBox]float64{}
		for _, bx := range lb {
			sum, count := 0.0, 0
			for _, p := range parents[bx.n] {
				if v, ok := pos[p]; ok {
					sum += v
					count++
				}
			}
			key[bx] = -1
			if count > 0 {
				key[bx] = sum / float64(count)
			}
		}
		sort.SliceStable(lb, func(i, j int) bool {
			if key[lb[i]] != key[lb[j]] {
				return key[lb[i]] < key[lb[j]]
			}
			return order[lb[i].n] < order[lb[j].n]
		})
		y, w := float64(svgMargin), 0.0
		for i, bx := range lb {
			bx.x, bx.y = x, y
			pos[bx.n] = float64(i)
			y += bx.h + svgNodeGap
			w = max(w, bx.w)
		}
		if len(lb) > 0 {
			x += w + svgLayerGap
		}
	}
	return boxes
}

// measure sizes a node's box.
func measure(n *Node) *svgBox {
	bx := &svgBox{n: n}
	bx.title = statusMark(n.Status) + nodeTitle(n)
	for _, r := range n.Rows {
		bx.name = append(bx.name, statusMark(r.Status)+r.Name)
		bx.typ = append(bx.typ, rowType(r))
		bx.keys = append(bx.keys, keysText(r))
	}
	for i := range n.Rows {
		bx.nameW = max(bx.nameW, textWidth(truncate(bx.name[i])))
		bx.typeW = max(bx.typeW, textWidth(truncate(bx.typ[i])))
		bx.keysW = max(bx.keysW, textWidth(bx.keys[i]))
	}
	inner := bx.nameW
	if bx.typeW > 0 {
		inner += svgColGap + bx.typeW
	}
	if bx.keysW > 0 {
		inner += svgColGap + bx.keysW
	}
	bx.w = max(inner, textWidth(truncate(bx.title))) + 2*svgPad
	bx.w = max(bx.w, 80)
	bx.h = svgHeaderH + float64(len(n.Rows))*svgRowH
	if len(n.Rows) > 0 {
		bx.h += 4
	}
	return bx
}

// rowY returns the y of the middle of row i of a box, or of its title when i < 0.
func (bx *svgBox) rowY(i int) float64 {
	if i < 0 {
		return bx.y + svgHeaderH/2
	}
	return bx.y + svgHeaderH + 2 + float64(i)*svgRowH + svgRowH/2
}

func writeSVGBox(b *strings.Builder, bx *svgBox) {
	n := bx.n
	stroke := statusColor(n.Status, "#8c959f")
	dash := ""
	if n.Kind == KindView || n.Kind == KindMaterializedView {
		dash = ` stroke-dasharray="5 3"`
	}
	fmt.Fprintf(b, "<g>\n<rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" rx=\"4\" fill=\"#ffffff\" stroke=\"%s\"%s/>\n",
		num(bx.x), num(bx.y), num(bx.w), num(bx.h), stroke, dash)
	fmt.Fprintf(b, "<path d=\"M%s %sh%sv%sh-%sz\" fill=\"%s\"/>\n",
		num(bx.x+0.5), num(bx.y+0.5), num(bx.w-1), num(svgHeaderH-0.5), num(bx.w-1), headerColor(n.Kind))
	deco := ""
	if n.Status == Dropped {
		deco = ` text-decoration="line-through"`
	}
	fmt.Fprintf(b, "<text x=\"%s\" y=\"%s\" font-weight=\"bold\" fill=\"%s\"%s>%s</text>\n",
		num(bx.x+svgPad), num(bx.y+svgHeaderH/2+4), statusColor(n.Status, colorText), deco, xmlText(bx.title))
	for i, r := range n.Rows {
		y := num(bx.rowY(i) + 4)
		color := statusColor(r.Status, colorText)
		attrs := ""
		if r.PK {
			attrs += ` font-weight="bold"`
		}
		if r.Status == Dropped {
			attrs += ` text-decoration="line-through"`
		}
		fmt.Fprintf(b, "<text x=\"%s\" y=\"%s\" fill=\"%s\"%s>%s</text>\n", num(bx.x+svgPad), y, color, attrs, xmlText(bx.name[i]))
		x := bx.x + svgPad + bx.nameW + svgColGap
		if bx.typ[i] != "" {
			fmt.Fprintf(b, "<text x=\"%s\" y=\"%s\" fill=\"%s\">%s</text>\n", num(x), y, colorMuted, xmlText(bx.typ[i]))
		}
		if bx.typeW > 0 {
			x += bx.typeW + svgColGap
		}
		if bx.keys[i] != "" {
			fmt.Fprintf(b, "<text x=\"%s\" y=\"%s\" fill=\"%s\">%s</text>\n", num(x), y, colorMuted, xmlText(bx.keys[i]))
		}
	}
	b.WriteString("</g>\n")
}

// writeSVGEdge draws an edge from the child's row to the parent's, with crow's foot
// marks for the cardinality at both ends: on the parent's side a bar for one, with a
// circle when it is optional, and on the child's side a crow's foot for many or a bar
// for one, with a circle (a child is always optional).
func writeSVGEdge(b *strings.Builder, e *Edge, from, to *svgBox) {
	if from == nil || to == nil {
		return
	}
	color := statusColor(e.Status, colorLine)
	dash := ""
	switch {
	case e.Kind == EdgeViewUses || (e.Kind == EdgeForeignKey && !e.Identifying):
		dash = ` stroke-dasharray="6 4"`
	case e.Kind == EdgeEnum:
		dash = ` stroke-dasharray="2 3"`
	}
	if e.Status != Unchanged {
		dash += ` stroke-width="2"`
	}
	y1, y2 := from.rowY(e.FromRow), to.rowY(e.ToRow)
	var x1, x2, dir1, dir2 float64 // dir is the way the edge leaves each box
	var d string
	if to.layer < from.layer {
		// The parent is to the left: leave the child's left side for the parent's right.
		x1, x2, dir1, dir2 = from.x, to.x+to.w, -1, 1
		mid := (x1 - x2) / 2
		d = fmt.Sprintf("M%s %sC%s %s %s %s %s %s", num(x1), num(y1), num(x1-mid), num(y1), num(x2+mid), num(y2), num(x2), num(y2))
	} else {
		// Same layer, a cycle or the node itself: loop out on the right.
		x1, x2, dir1, dir2 = from.x+from.w, to.x+to.w, 1, 1
		out := max(x1, x2) + 40
		if from == to {
			y2 = to.rowY(e.ToRow)
			if y1 == y2 {
				y2 += 6
			}
		}
		d = fmt.Sprintf("M%s %sC%s %s %s %s %s %s", num(x1), num(y1), num(out), num(y1), num(out), num(y2), num(x2), num(y2))
	}
	fmt.Fprintf(b, "<path d=\"%s\" stroke=\"%s\"%s/>\n", d, color, dash)
	if e.Kind == EdgeViewUses {
		// An arrowhead at what the view reads.
		fmt.Fprintf(b, "<path d=\"M%s %sl%s -4M%s %sl%s 4\" stroke=\"%s\"/>\n",
			num(x2), num(y2), num(dir2*8), num(x2), num(y2), num(dir2*8), color)
		return
	}
	writeSVGMarks(b, x2, y2, dir2, !e.ParentOptional, false, color)
	writeSVGMarks(b, x1, y1, dir1, false, !e.ChildUnique, color)
}

// writeSVGMarks draws the cardinality marks at an end of an edge, at x, y, the edge
// leaving in direction dir (1 right, -1 left): a bar for one, a crow's foot for many,
// and a circle further out for zero, unless required.
func writeSVGMarks(b *strings.Builder, x, y, dir float64, required, many bool, color string) {
	if many {
		fmt.Fprintf(b, "<path d=\"M%s %sL%s %sL%s %s\" stroke=\"%s\"/>\n",
			num(x), num(y-5), num(x+dir*10), num(y), num(x), num(y+5), color)
	} else {
		fmt.Fprintf(b, "<path d=\"M%s %sv10\" stroke=\"%s\"/>\n", num(x+dir*6), num(y-5), color)
	}
	if required {
		fmt.Fprintf(b, "<path d=\"M%s %sv10\" stroke=\"%s\"/>\n", num(x+dir*11), num(y-5), color)
	} else {
		fmt.Fprintf(b, "<circle cx=\"%s\" cy=\"%s\" r=\"4\" fill=\"#ffffff\" stroke=\"%s\"/>\n", num(x+dir*16), num(y), color)
	}
}
