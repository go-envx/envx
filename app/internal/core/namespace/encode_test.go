package namespace

import (
	"reflect"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// selectAndEncode parses source, reduces every variable to selected, and
// returns the encoded document.
func selectAndEncode(
	t *testing.T, source string, declared, selected []string,
) (specs map[string]Spec, encoded string) {
	t.Helper()
	specs, err := Parse([]byte(source), "source.yaml", declared)
	if err != nil {
		t.Fatalf("Parse source: %v", err)
	}
	reduced := make(map[string]Spec, len(specs))
	for key := range specs {
		reduced[key] = specs[key].Select(selected)
	}
	data, err := Encode(reduced)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return specs, string(data)
}

// TestEncodeSelected verifies the exact minimal document written for a
// selection of environments.
func TestEncodeSelected(t *testing.T) {
	t.Parallel()
	declared := []string{"development", "staging", "production"}
	tests := []struct {
		name     string
		source   string
		selected []string
		want     string
	}{
		{
			name: "drops comments, blank lines, anchors, and default schema fields",
			source: testutil.YAML(`
				# file comment

				zone: &zone eu # why
				app-env:
				  $type: string
				  $required: false
				  $internal: false
				  $default: *zone
			`),
			selected: []string{"production"},
			want:     "app-env: eu\nzone: eu\n",
		},
		{
			name: "one environment collapses an unconstrained variable",
			source: testutil.YAML(`
				host:
				  $default: localhost
				  production: db.internal
				hosts:
				  production: [a, b]
			`),
			selected: []string{"production"},
			want:     "host: db.internal\nhosts:\n  - a\n  - b\n",
		},
		{
			name: "one environment keeps a constrained variable's schema",
			source: testutil.YAML(`
				workers:
				  $max: 8
				  $min: 1
				  $type: integer
				  $enum: [2, 4]
				  $required: true
				  $internal: true
				  $default: 2
				  production: 4
			`),
			selected: []string{"production"},
			want: testutil.YAML(`
				workers:
				  $internal: true
				  $required: true
				  $type: integer
				  $enum:
				    - "2"
				    - "4"
				  $min: "1"
				  $max: "8"
				  production: "4"
			`),
		},
		{
			name: "default stays while one selected environment uses it",
			source: testutil.YAML(`
				host:
				  $default: localhost
				  development: dev.internal
				  production: db.internal
			`),
			selected: []string{"staging", "production"},
			want:     "host:\n  $default: localhost\n  production: db.internal\n",
		},
		{
			name: "default goes once every selected environment overrides it",
			source: testutil.YAML(`
				host:
				  $default: localhost
				  staging: st.internal
				  production: db.internal
			`),
			selected: []string{"staging", "production"},
			want:     "host:\n  production: db.internal\n  staging: st.internal\n",
		},
		{
			name: "unset variables stay declared and unset",
			source: testutil.YAML(`
				optional:
				  development: x
				needed:
				  $required: true
				  development: x
			`),
			selected: []string{"production"},
			want:     "needed:\n  $required: true\noptional: {}\n",
		},
		{
			name:     "null and empty values stay set and blank",
			source:   "a:\nb: \"\"\nc: []\nd:\n  production: ~\n",
			selected: []string{"production"},
			want:     "a: \"\"\nb: \"\"\nc: []\nd: \"\"\n",
		},
		{name: "empty document", selected: []string{"production"}, want: "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			specs, got := selectAndEncode(t, tt.source, declared, tt.selected)
			if got != tt.want {
				t.Errorf("encoded:\n%s\nwant:\n%s", got, tt.want)
			}

			// A bundle declares only the selected environments.
			reparsed, err := Parse([]byte(got), "encoded.yaml", tt.selected)
			if err != nil {
				t.Fatalf("Parse encoded: %v\n%s", err, got)
			}
			if len(reparsed) != len(specs) {
				t.Fatalf("reparsed %d variables, want %d", len(reparsed), len(specs))
			}
			for key, before := range specs {
				after := reparsed[key]
				// An explicit "$type: string" is dropped as the default.
				before.Schema.HasType = after.Schema.HasType
				if !reflect.DeepEqual(after.Schema, before.Schema) {
					t.Errorf("%s schema = %+v, want %+v", key, after.Schema, before.Schema)
				}
				for _, env := range tt.selected {
					wantLeaf, _, wantSet := before.ResolveForEnv(env)
					gotLeaf, _, gotSet := after.ResolveForEnv(env)
					if gotSet != wantSet || !reflect.DeepEqual(gotLeaf, wantLeaf) {
						t.Errorf("%s in %s = %+v (set %t), want %+v (set %t)",
							key, env, gotLeaf, gotSet, wantLeaf, wantSet)
					}
				}
			}
		})
	}
}

// TestSelectDropsUnreachableLeaves verifies Leaves reports only values a
// selected environment can resolve to.
func TestSelectDropsUnreachableLeaves(t *testing.T) {
	t.Parallel()
	specs, err := Parse(
		[]byte("a:\n  $default: base\n  dev: d\n  prod: p\n"), "a.yaml",
		[]string{"dev", "prod", "test"},
	)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		selected []string
		want     []string
	}{
		{selected: []string{"prod"}, want: []string{"p"}},
		{selected: []string{"test"}, want: []string{"base"}},
		{selected: []string{"dev", "prod"}, want: []string{"d", "p"}},
		{selected: []string{"prod", "test"}, want: []string{"base", "p"}},
	}
	for _, tt := range tests {
		var got []string
		for _, leaf := range specs["A"].Select(tt.selected).Leaves() {
			got = append(got, leaf.Items...)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("leaves for %v = %q, want %q", tt.selected, got, tt.want)
		}
	}
}

// FuzzEncodePreservesValues verifies any value survives encoding as shorthand,
// as an environment entry, and as a list item.
func FuzzEncodePreservesValues(f *testing.F) {
	for _, seed := range []string{
		"", " ", "3000", "0x1F", "true", "null", "~", "yes", "2024-01-01", "<<", "*a",
		"&a", "# no", "a # b", "a: b", "{{ HOST }}:{{ PORT }}", "- x", "\n", "a\n",
		"\n\na\n\n", "  a\nb", "a\r\nb", "a\rb", "\ta", "a\t", `"q"`, "'q'", `\n`,
		"\u0085", "\u2028", "\ufeff", "\x00", "\x1b[0m", "é", "🔐",
		"-----BEGIN KEY-----\nabc\n-----END KEY-----\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if !utf8.ValidString(value) {
			t.Skip("YAML text is always valid UTF-8")
		}
		scalar := Leaf{Items: []string{value}}
		list := Leaf{Items: []string{value, "x", value}, List: true}
		data, err := Encode(map[string]Spec{
			"A": {RawKey: "a", shorthand: true, hasDefault: true, defaultVal: scalar},
			"B": {RawKey: "b", byEnv: map[string]Leaf{"dev": scalar, "prod": list}},
			"C": {RawKey: "c", shorthand: true, hasDefault: true, defaultVal: list},
		})
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		specs, err := Parse(data, "fuzz.yaml", []string{"dev", "prod"})
		if err != nil {
			t.Fatalf("Parse: %v\n%s", err, data)
		}
		for _, check := range []struct {
			key, env string
			want     Leaf
		}{
			{"A", "dev", scalar}, {"B", "dev", scalar}, {"B", "prod", list}, {"C", "dev", list},
		} {
			got, _, _ := specs[check.key].ResolveForEnv(check.env)
			if !reflect.DeepEqual(got, check.want) {
				t.Errorf("%s in %s = %q, want %q\n%s",
					check.key, check.env, got.Items, check.want.Items, data)
			}
		}
	})
}
