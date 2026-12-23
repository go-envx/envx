package syntax_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/resolve/syntax"
)

// TestVariables verifies scanning trims names, honors escapes, and treats
// unterminated openers as literal text.
func TestVariables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// text is the scanned value.
		text string
		// want lists the expected reference names.
		want []string
	}{
		{text: "postgresql://db:5432"},
		{text: "${  HOST  }", want: []string{"HOST"}},
		{text: "${A}${B}:${A}", want: []string{"A", "B", "A"}},
		{text: `\${HOST}`},
		{text: `\${LITERAL} ${HOST}`, want: []string{"HOST"}},
		{text: "a${b"},
		{text: `a\b`},
	}

	var g syntax.Grammar
	for _, tt := range tests {
		if got := g.Variables(tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("Variables(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

// TestSecrets verifies names with a scheme are secret references, wherever they
// appear, and never variables.
func TestSecrets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// text is the scanned value.
		text string
		// want lists the expected secret references.
		want []string
		// whole reports whether text is exactly one reference.
		whole bool
	}{
		{text: "${op://v/i/f}", want: []string{"op://v/i/f"}, whole: true},
		{text: "${ op://v/my item/f }", want: []string{"op://v/my item/f"}, whole: true},
		{text: "${op1://v/i/f}", want: []string{"op1://v/i/f"}, whole: true},
		{
			text: "pg://u:${op://a/b/c}@${HOST}/${secret://d/e}",
			want: []string{"op://a/b/c", "secret://d/e"},
		},
		{text: "${HOST}", whole: true},
		{text: `\${op://v/i/f}`},
		{text: "op://v/i/f"},
	}

	var g syntax.Grammar
	for _, tt := range tests {
		if got := g.Secrets(tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("Secrets(%q) = %v, want %v", tt.text, got, tt.want)
		}
		if got := g.IsReference(tt.text); got != tt.whole {
			t.Errorf("IsReference(%q) = %v, want %v", tt.text, got, tt.whole)
		}
		for _, name := range g.Variables(tt.text) {
			if name != "HOST" {
				t.Errorf("Variables(%q) includes %q", tt.text, name)
			}
		}
	}
}

// TestBareSchemes verifies text starting with a bare scheme is one secret
// reference, taken literally, and that its escape leaves an ordinary template.
func TestBareSchemes(t *testing.T) {
	t.Parallel()

	g := syntax.New("op")
	tests := []struct {
		// text is the scanned value.
		text string
		// secrets lists the expected secret references.
		secrets []string
		// want is the substituted text, each name rendered as <name>.
		want string
		// rewritten is the text with each secret's name uppercased.
		rewritten string
	}{
		{
			text: "op://v/${X}/f", secrets: []string{"op://v/${X}/f"},
			want: "<op://v/${X}/f>", rewritten: "OP://V/${X}/F",
		},
		{text: `\op://v/${X}/f`, want: "op://v/<X>/f", rewritten: `\op://v/${X}/f`},
		{text: "x op://v", want: "x op://v", rewritten: "x op://v"},
		{text: "bws://v", want: "bws://v", rewritten: "bws://v"},
		{text: `\bws://v`, want: `\bws://v`, rewritten: `\bws://v`},
	}
	for _, tt := range tests {
		if got := g.Secrets(tt.text); !slices.Equal(got, tt.secrets) {
			t.Errorf("Secrets(%q) = %v, want %v", tt.text, got, tt.secrets)
		}
		got, err := g.Substitute(tt.text, func(name string) (string, error) {
			return "<" + name + ">", nil
		})
		if err != nil || got != tt.want {
			t.Errorf("Substitute(%q) = %q, %v; want %q", tt.text, got, err, tt.want)
		}
		got, err = g.RewriteSecrets(tt.text, func(name string) (string, error) {
			return strings.ToUpper(name), nil
		})
		if err != nil || got != tt.rewritten {
			t.Errorf("RewriteSecrets(%q) = %q, %v; want %q",
				tt.text, got, err, tt.rewritten)
		}
	}
}

// TestRewriteSecrets verifies only the names of secret references change, and a
// rewrite error aborts.
func TestRewriteSecrets(t *testing.T) {
	t.Parallel()

	var g syntax.Grammar
	text := `a\${A} ${ B } \\${ op://v/i/f } \${op://x/y/z} c`
	want := `a\${A} ${ B } \\${ OP://V/I/F } \${op://x/y/z} c`
	got, err := g.RewriteSecrets(text, func(name string) (string, error) {
		return strings.ToUpper(name), nil
	})
	if err != nil || got != want {
		t.Errorf("RewriteSecrets(%q) = %q, %v; want %q", text, got, err, want)
	}

	errRewrite := errors.New("rewrite")
	_, err = g.RewriteSecrets("${op://v}", func(string) (string, error) {
		return "", errRewrite
	})
	if !errors.Is(err, errRewrite) {
		t.Errorf("RewriteSecrets error = %v, want %v", err, errRewrite)
	}
}

// TestHasEscape verifies escape detection requires a following reference.
func TestHasEscape(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"plain text":                         false,
		"prefix ${VAR} suffix":               false,
		`prefix \${VAR} suffix`:              true,
		`lone backslash \ without reference`: false,
	}

	var g syntax.Grammar
	for text, want := range tests {
		if got := g.HasEscape(text); got != want {
			t.Errorf("HasEscape(%q) = %v, want %v", text, got, want)
		}
	}
}

// TestSubstitute verifies references are replaced, escapes render literally,
// and lookup errors abort substitution.
func TestSubstitute(t *testing.T) {
	t.Parallel()

	values := map[string]string{"SCHEME": "https", "HOST": "db.local"}
	errMissing := errors.New("missing")
	lookup := func(name string) (string, error) {
		v, ok := values[name]
		if !ok {
			return "", errMissing
		}
		return v, nil
	}

	tests := []struct {
		// text is the substituted value.
		text string
		// want is the expected result.
		want string
		// wantErr is the expected lookup error.
		wantErr error
	}{
		{text: "${SCHEME}://${ HOST }:5432", want: "https://db.local:5432"},
		{text: `\${HOST} ${HOST}`, want: "${HOST} db.local"},
		{text: `a\\${HOST}`, want: `a\db.local`},
		{text: `\\\${HOST}`, want: `\${HOST}`},
		{text: `${HOST}\\\\${HOST}`, want: `db.local\\db.local`},
		{text: `\\a\\b ${HOST}\\`, want: `\\a\\b db.local\\`},
		{text: "a${b", want: "a${b"},
		{text: "${SCHEME}${UNKNOWN}", wantErr: errMissing},
	}

	var g syntax.Grammar
	for _, tt := range tests {
		got, err := g.Substitute(tt.text, lookup)
		if !errors.Is(err, tt.wantErr) {
			t.Errorf("Substitute(%q) error = %v, want %v", tt.text, err, tt.wantErr)
			continue
		}
		if got != tt.want {
			t.Errorf("Substitute(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// FuzzSubstitute verifies substitution never fails with a total lookup and leaves
// text without references or escapes unchanged.
func FuzzSubstitute(f *testing.F) {
	for _, seed := range []string{
		"", "${A}", `\${A}`, `\\${A}`, "a${b", "${ x }y${z}", "${op://v/i/f}",
		`\${op://v/i/f}`,
	} {
		f.Add(seed)
	}
	var g syntax.Grammar
	f.Fuzz(func(t *testing.T, text string) {
		got, err := g.Substitute(text, func(string) (string, error) {
			return "value", nil
		})
		if err != nil {
			t.Fatalf("Substitute(%q): %v", text, err)
		}
		references := len(g.Variables(text)) + len(g.Secrets(text))
		if references == 0 && !g.HasEscape(text) && got != text {
			t.Errorf("Substitute(%q) = %q, want unchanged", text, got)
		}
	})
}
