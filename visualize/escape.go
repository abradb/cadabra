package visualize

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLabel is the most runes of a name a diagram shows; a longer one is cut short with
// "...".
const maxLabel = 64

// maxID is the most bytes of a name an ID keeps, before a suffix that makes it unique.
const maxID = 48

// truncate cuts s to maxLabel runes, ending with "..." when it was longer.
func truncate(s string) string {
	if utf8.RuneCountInString(s) <= maxLabel {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLabel-3]) + "..."
}

// allocator gives each node a unique ID made only of ASCII letters, digits, _ and ., so
// that no name can be read as syntax in any output format.
type allocator struct{ taken map[string]bool }

func newAllocator() *allocator { return &allocator{taken: map[string]bool{}} }

// id returns the ID of the node schemaName.name: the name, with the schema when
// qualified, with every other character replaced by _, cut to maxID bytes, and with
// _2, _3, ... added when an earlier node has it. A name that is already safe keeps its
// spelling, so that the common case reads naturally.
func (a *allocator) id(schemaName, name string, qualified bool) string {
	raw := name
	if qualified {
		raw = schemaName + "." + name
	}
	var b strings.Builder
	for _, r := range raw {
		if r < utf8.RuneSelf && (r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	base := b.String()
	if base == "" {
		base = "_"
	}
	if len(base) > maxID {
		base = base[:maxID]
	}
	id := base
	for i := 2; a.taken[strings.ToLower(id)]; i++ {
		id = base + "_" + strconv.Itoa(i)
	}
	// Taken without regard to case, so IDs stay distinct in renderers that fold case.
	a.taken[strings.ToLower(id)] = true
	return id
}

// mermaidText returns s as text for a Mermaid quoted string (an entity label, a
// relationship label or an attribute comment). Mermaid looks for directives (%%{...}%%)
// and comments (%%) anywhere in a diagram, rewrites HTML-like tags, decodes #name;
// entity codes, and may show labels as HTML, and its grammar reads a quote, a newline
// or a backslash as the end of a string. So only letters, digits, combining marks and
// a few harmless punctuation characters are kept: every other character, whitespace
// included (Mermaid 11 finds "direction TB" anywhere in a line), becomes _. An empty
// result becomes _, as Mermaid rejects an empty entity name.
func mermaidText(s string) string {
	s = truncate(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
			b.WriteRune(r)
		case strings.ContainsRune("_-.$(),:/+@", r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// mermaidWord returns s as a Mermaid attribute type or name, which the grammar reads
// as a word of ASCII letters, digits, _, -, (, ), [ and ], starting with a letter or _.
// A comma or dot becomes -, as in numeric(10-2), and any other character _. A word
// Mermaid reads as a key (PK, FK or UK, in any case, alone or before a character that
// ends a word) gets a leading _.
func mermaidWord(s string) string {
	s = truncate(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune("_()[]-", r)):
			b.WriteRune(r)
		case r == ',' || r == '.':
			b.WriteByte('-')
		default:
			b.WriteByte('_')
		}
	}
	w := b.String()
	if w == "" || !(w[0] == '_' || w[0] >= 'a' && w[0] <= 'z' || w[0] >= 'A' && w[0] <= 'Z') {
		return "_" + w
	}
	if len(w) >= 2 {
		lower := strings.ToLower(w[:2])
		if (lower == "pk" || lower == "fk" || lower == "uk") && (len(w) == 2 || !isWordByte(w[2])) {
			return "_" + w
		}
	}
	return w
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// xmlText returns s escaped for XML text or a double- or single-quoted attribute value:
// in an SVG, or in a Graphviz HTML-like label, which Graphviz parses as XML. Characters
// XML doesn't allow (most control characters, unpaired surrogates, U+FFFE and U+FFFF)
// and invalid UTF-8 become U+FFFD, and a line break a space. A backslash is written as
// a character reference, so that Graphviz never reads it as an escape such as \N.
func xmlText(s string) string {
	s = truncate(strings.ToValidUTF8(s, "\uFFFD"))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&#39;")
		case r == '\\':
			b.WriteString("&#92;")
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0xfffe || r == 0xffff || (r >= 0xd800 && r < 0xe000):
			b.WriteRune('\uFFFD')
		case unicode.In(r, unicode.Bidi_Control):
			// Reordering marks could make a name look like another in the output.
			b.WriteRune('\uFFFD')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// dotID returns id, which the allocator made of safe characters, as a quoted DOT ID.
// It escapes quotes and backslashes anyway, so that it is safe whatever it is given.
func dotID(id string) string {
	id = strings.ReplaceAll(id, `\`, `\\`)
	id = strings.ReplaceAll(id, `"`, `\"`)
	id = strings.ReplaceAll(id, "\n", " ")
	return `"` + id + `"`
}
