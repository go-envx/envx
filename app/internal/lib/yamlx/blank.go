package yamlx

import (
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// PreserveBlankLines reinserts the blank lines from original into rendered.
//
// The YAML node model does not retain blank lines, so re-encoding an edited node
// tree collapses the separators an author placed between entries. This restores
// them heuristically: each blank line is treated as belonging to the next
// content line, and blank runs are reinserted before the matching line in the
// rendered output. Lines are matched by their trimmed text in document order, so
// added lines gain no separator and removed lines drop theirs. When original is
// empty, or a reinserted line would change a value (such as one landing inside a
// multiline quoted scalar), rendered is returned unchanged.
func PreserveBlankLines(original, rendered []byte) []byte {
	if len(original) == 0 {
		return rendered
	}

	markers := blankMarkers(original)
	if len(markers) == 0 {
		return rendered
	}

	renderedLines := strings.Split(string(rendered), "\n")
	out := make([]string, 0, len(renderedLines))
	cursor := 0
	existingBlanks := 0
	var tracker blockScalarTracker
	for _, line := range renderedLines {
		trimmed := strings.TrimSpace(line)
		inside, exitedKeep := tracker.step(line)
		if inside {
			out = append(out, line)
			if trimmed == "" {
				existingBlanks++
			} else {
				existingBlanks = 0
			}
			continue
		}
		if trimmed == "" {
			out = append(out, line)
			existingBlanks++
			continue
		}
		if index := matchMarker(markers, cursor, trimmed); index >= 0 {
			if !exitedKeep {
				for range max(0, markers[index].blankBefore-existingBlanks) {
					out = append(out, "")
				}
			}
			cursor = index + 1
		}
		out = append(out, line)
		existingBlanks = 0
	}
	restored := []byte(strings.Join(out, "\n"))
	if !sameContent(rendered, restored) {
		return rendered
	}
	return restored
}

// sameContent reports whether a and b decode to the same YAML nodes, ignoring
// comments and layout.
func sameContent(a, b []byte) bool {
	var docA, docB yaml.Node
	if yaml.Unmarshal(a, &docA) != nil || yaml.Unmarshal(b, &docB) != nil {
		return false
	}
	return sameNode(&docA, &docB)
}

// sameNode compares two nodes by kind, tag, value, and children. Aliases match
// by name, since their targets are compared where they are defined.
func sameNode(a, b *yaml.Node) bool {
	return a.Kind == b.Kind && a.Tag == b.Tag && a.Value == b.Value &&
		slices.EqualFunc(a.Content, b.Content, sameNode)
}

// blankMarker records one content line and the blank lines that preceded it.
type blankMarker struct {
	// text is the trimmed content of the line.
	text string
	// blankBefore counts the blank lines immediately preceding the line.
	blankBefore int
}

// blankMarkers reduces original to its content lines outside YAML block
// scalars, each carrying the count of blank lines that immediately preceded it.
func blankMarkers(original []byte) []blankMarker {
	var markers []blankMarker
	blank := 0
	var tracker blockScalarTracker
	for _, line := range strings.Split(string(original), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			blank++
			continue
		}
		if inside, _ := tracker.step(line); inside {
			blank = 0
			continue
		}
		markers = append(markers, blankMarker{text: trimmed, blankBefore: blank})
		blank = 0
	}
	return markers
}

// blockScalarTracker tracks whether the current line lies inside a YAML block
// scalar (literal | or folded >) so semantic blank lines inside multiline
// scalar values are neither used as formatting anchors nor duplicated.
type blockScalarTracker struct {
	inBlock      bool
	keepChomp    bool
	parentIndent int
}

// step advances the tracker by one line. inside reports whether line is a
// content line inside an active block scalar; exitedKeep reports whether line
// ended a keep-chomping block scalar (|+ or >+), meaning any blank lines
// inserted immediately before line would become part of the scalar's value.
func (t *blockScalarTracker) step(line string) (inside, exitedKeep bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return t.inBlock, false
	}
	indent := leadingSpaces(line)
	if t.inBlock {
		if indent > t.parentIndent {
			return true, false
		}
		exitedKeep = t.keepChomp
		t.inBlock = false
		t.keepChomp = false
	}
	if isHeader, keep := blockScalarHeader(trimmed); isHeader {
		t.inBlock = true
		t.keepChomp = keep
		t.parentIndent = indent
	}
	return false, exitedKeep
}

// leadingSpaces counts the leading space characters of line.
func leadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

// blockScalarHeader reports whether trimmed (a non-empty, whitespace-trimmed
// YAML line) opens a block scalar (| or >) and whether it uses keep chomping
// (+).
func blockScalarHeader(trimmed string) (isHeader, keepChomp bool) {
	if trimmed == "" || trimmed[0] == '#' {
		return false, false
	}
	rest := trimmed
	for strings.HasPrefix(rest, "- ") || strings.HasPrefix(rest, "-\t") {
		rest = strings.TrimSpace(rest[1:])
	}
	if idx := mappingValueSep(rest); idx >= 0 {
		rest = strings.TrimSpace(rest[idx+1:])
	}
	fields := strings.Fields(rest)
	var tokens []string
	for _, f := range fields {
		if strings.HasPrefix(f, "#") {
			break
		}
		tokens = append(tokens, f)
	}
	if len(tokens) == 0 {
		return false, false
	}
	for _, prop := range tokens[:len(tokens)-1] {
		if !strings.HasPrefix(prop, "&") && !strings.HasPrefix(prop, "!") {
			return false, false
		}
	}
	indicator := tokens[len(tokens)-1]
	if !isBlockIndicator(indicator) {
		return false, false
	}
	return true, strings.Contains(indicator, "+")
}

// mappingValueSep returns the index of the first YAML mapping ':' separator
// outside quotes in s, or -1 if none exists.
func mappingValueSep(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				if quote == '\'' && i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '#':
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return -1
			}
		case ':':
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				return i
			}
		}
	}
	return -1
}

// isBlockIndicator reports whether token is a YAML block scalar header
// indicator such as |, |-, |+, |2, >-2, or >2+.
func isBlockIndicator(token string) bool {
	if token == "" || (token[0] != '|' && token[0] != '>') {
		return false
	}
	rest := token[1:]
	switch len(rest) {
	case 0:
		return true
	case 1:
		return rest[0] == '+' || rest[0] == '-' || (rest[0] >= '1' && rest[0] <= '9')
	case 2:
		a, b := rest[0], rest[1]
		return ((a == '+' || a == '-') && (b >= '1' && b <= '9')) ||
			((a >= '1' && a <= '9') && (b == '+' || b == '-'))
	default:
		return false
	}
}

// matchMarker returns the index of the first marker at or after cursor whose text
// equals trimmed, or -1 when none matches. An empty trimmed line never matches so
// blank runs are anchored only to real content.
func matchMarker(markers []blankMarker, cursor int, trimmed string) int {
	if trimmed == "" {
		return -1
	}
	for index := cursor; index < len(markers); index++ {
		if markers[index].text == trimmed {
			return index
		}
	}
	return -1
}
