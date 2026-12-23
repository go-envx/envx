package syntax

import (
	"regexp"
	"slices"
	"strings"
)

// escape makes the following reference literal: the backslash is dropped and the
// matched text is kept verbatim. Doubled before a reference, it is one literal
// backslash. Anywhere else it is ordinary text.
const escape = '\\'

// schemeSeparator marks a reference name as a secret reference, such as
// "secret://group/key". Variable names cannot contain it.
const schemeSeparator = "://"

// referencePattern matches ${NAME} at the scan position; group 1 is the name.
var referencePattern = regexp.MustCompile(`\A\$\{([^}]*)\}`)

// Grammar is the ${NAME} reference syntax. The zero Grammar has no bare schemes.
type Grammar struct {
	// bare lists the schemes whose references need no ${} as a whole value.
	bare []string
}

// token is one scanned span: literal text or a reference name.
type token struct {
	// text is the literal content or the trimmed reference name.
	text string
	// before and after are the source text around a reference's name; before is
	// the whole source of a literal, including escapes.
	before, after string
	// reference marks a reference span.
	reference bool
}

// New returns a grammar in which text starting with one of the bare schemes, such
// as "op", is a secret reference as a whole.
func New(bare ...string) Grammar {
	return Grammar{bare: bare}
}

// IsSecret reports whether a reference name is a secret reference, such as
// "op://vault/item/field", instead of a variable name.
func IsSecret(name string) bool {
	return strings.Contains(name, schemeSeparator)
}

// Variables returns the variable names referenced by text in order, excluding
// escaped references.
func (g Grammar) Variables(text string) []string {
	return g.names(text, false)
}

// Secrets returns the secret references in text in order, excluding escaped
// references.
func (g Grammar) Secrets(text string) []string {
	return g.names(text, true)
}

// names returns the names of the secret or variable references in text.
func (g Grammar) names(text string, secret bool) []string {
	var names []string
	for _, tok := range g.tokenize(text) {
		if tok.reference && IsSecret(tok.text) == secret {
			names = append(names, tok.text)
		}
	}
	return names
}

// IsReference reports whether text is exactly one reference.
func (g Grammar) IsReference(text string) bool {
	tokens := g.tokenize(text)
	return len(tokens) == 1 && tokens[0].reference
}

// HasEscape reports whether text contains a backslash that escapes a reference or
// another backslash.
func (g Grammar) HasEscape(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] != escape {
			continue
		}
		if _, _, ok := matchAt(text, i+1); ok {
			return true
		}
	}
	return false
}

// Substitute replaces every reference in text with lookup's result and renders
// escaped references literally. The first lookup error is returned.
func (g Grammar) Substitute(
	text string, lookup func(name string) (string, error),
) (string, error) {
	var b strings.Builder
	for _, tok := range g.tokenize(text) {
		if !tok.reference {
			b.WriteString(tok.text)
			continue
		}
		resolved, err := lookup(tok.text)
		if err != nil {
			return "", err
		}
		b.WriteString(resolved)
	}
	return b.String(), nil
}

// RewriteSecrets replaces the name of each secret reference with rewrite's
// result, leaving everything else as written, including escapes. The first
// rewrite error is returned.
func (g Grammar) RewriteSecrets(
	text string, rewrite func(name string) (string, error),
) (string, error) {
	var b strings.Builder
	for _, tok := range g.tokenize(text) {
		b.WriteString(tok.before)
		if !tok.reference {
			continue
		}
		name := tok.text
		if IsSecret(name) {
			rewritten, err := rewrite(name)
			if err != nil {
				return "", err
			}
			name = rewritten
		}
		b.WriteString(name)
		b.WriteString(tok.after)
	}
	return b.String(), nil
}

// tokenize scans text into literal and reference spans. Text matching no
// reference, including an unterminated opener, is literal. A bare reference is
// one span; escaping it drops the backslash and leaves ordinary text.
func (g Grammar) tokenize(text string) []token {
	if g.isBare(text) {
		return []token{{text: text, reference: true}}
	}
	var tokens []token
	var lit strings.Builder
	start, i := 0, 0
	if text != "" && text[0] == escape && g.isBare(text[1:]) {
		i = 1
	}

	flush := func(end int) {
		if lit.Len() > 0 {
			tokens = append(tokens, token{text: lit.String(), before: text[start:end]})
			lit.Reset()
		}
	}

	for i < len(text) {
		run := 0
		for i+run < len(text) && text[i+run] == escape {
			run++
		}
		ref, width, ok := matchAt(text, i+run)
		if !ok {
			next := i + max(run, 1)
			lit.WriteString(text[i:next])
			i = next
			continue
		}
		// Each pair of backslashes is a literal one; an odd one left over escapes
		// the reference.
		lit.WriteString(text[i : i+run/2])
		i += run
		if run%2 == 1 {
			lit.WriteString(text[i : i+width])
			i += width
			continue
		}
		flush(i)
		tokens = append(tokens, ref)
		i += width
		start = i
	}

	flush(len(text))
	return tokens
}

// isBare reports whether text starts with a bare scheme.
func (g Grammar) isBare(text string) bool {
	scheme, _, ok := strings.Cut(text, schemeSeparator)
	return ok && slices.Contains(g.bare, scheme)
}

// matchAt reports whether a reference begins at position i, returning its token
// and width.
func matchAt(text string, i int) (ref token, width int, ok bool) {
	sub := text[i:]
	m := referencePattern.FindStringSubmatchIndex(sub)
	if m == nil {
		return token{}, 0, false
	}
	name := strings.TrimSpace(sub[m[2]:m[3]])
	start := m[2] + strings.Index(sub[m[2]:m[3]], name)
	return token{
		text:      name,
		before:    sub[:start],
		after:     sub[start+len(name) : m[1]],
		reference: true,
	}, m[1], true
}
