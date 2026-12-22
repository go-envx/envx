package namespace

import (
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestPruneResolvesDanglingAliases verifies pruning resolves aliases whose
// anchors live in removed environment entries while keeping retained anchors
// intact.
func TestPruneResolvesDanglingAliases(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		source   string
		selected []string
		wantVars map[string]string
		contains []string
	}{
		{
			name: "scalar anchor in pruned env",
			source: testutil.YAML(`
				api_url:
				  staging: &shared_url https://api.example.com # staging comment
				  production: *shared_url
				replica_url:
				  $default: *shared_url
				  $enum: [*shared_url, https://backup.example.com]
			`),
			selected: []string{"production"},
			wantVars: map[string]string{
				"API_URL":     "https://api.example.com",
				"REPLICA_URL": "https://api.example.com",
			},
		},
		{
			name: "sequence and nested anchors in pruned env",
			source: testutil.YAML(`
				base:
				  staging: &item_pruned one
				  production: &item_kept two
				hosts:
				  staging: &shared_list [*item_pruned, *item_kept]
				  production: *shared_list
				extra:
				  staging:
				    - &primary a.internal
				    - b.internal
				  production:
				    - *primary
				    - c.internal
			`),
			selected: []string{"production"},
			wantVars: map[string]string{
				"BASE":  "two",
				"HOSTS": "one,two",
				"EXTRA": "a.internal,c.internal",
			},
			contains: []string{"&item_kept", "*item_kept"},
		},
		{
			name: "redefined anchor name resolves pruned target by pointer",
			source: testutil.YAML(`
				first:
				  staging: &val from-staging
				  production: *val
				second:
				  production: &val from-prod
				third:
				  production: *val
			`),
			selected: []string{"production"},
			wantVars: map[string]string{
				"FIRST":  "from-staging",
				"SECOND": "from-prod",
				"THIRD":  "from-prod",
			},
			contains: []string{"&val from-prod", "*val"},
		},
		{
			name: "aliased environment keys",
			source: testutil.YAML(`
				keys:
				  staging: &dev_key staging
				  production: &prod_key production
				other:
				  *dev_key: drop-me
				  *prod_key: keep-me
			`),
			selected: []string{"production"},
			wantVars: map[string]string{
				"KEYS":  "production",
				"OTHER": "keep-me",
			},
		},
	}

	declared := []string{"staging", "production"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pruned, err := Prune([]byte(tt.source), "ns.yaml", declared, tt.selected)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			specs, err := Parse(pruned, "ns.yaml", tt.selected)
			if err != nil {
				t.Fatalf("Parse on pruned output failed: %v\n%s", err, pruned)
			}
			for key, want := range tt.wantVars {
				spec, ok := specs[key]
				if !ok {
					t.Fatalf("missing key %q in parsed output:\n%s", key, pruned)
				}
				leaf, _, present := spec.ResolveForEnv("production")
				if !present {
					t.Fatalf("key %q has no production value:\n%s", key, pruned)
				}
				if got := leaf.Literal(","); got != want {
					t.Errorf("%s = %q, want %q\n%s", key, got, want, pruned)
				}
			}
			for _, sub := range tt.contains {
				if !strings.Contains(string(pruned), sub) {
					t.Errorf("pruned output missing %q:\n%s", sub, pruned)
				}
			}
		})
	}
}

// TestPruneRejectsUndeclaredEnvironment verifies Prune validates against all
// declared environments before removing unselected keys.
func TestPruneRejectsUndeclaredEnvironment(t *testing.T) {
	t.Parallel()

	src := testutil.YAML(`
		port:
		  $default: 1234
		  producton: 5678
	`)
	_, err := Prune(
		[]byte(src), "ns.yaml", []string{"development", "production"}, []string{"production"},
	)
	if err == nil {
		t.Fatal("Prune succeeded with undeclared environment, want error")
	}
	if !strings.Contains(err.Error(), `undeclared environment "producton"`) {
		t.Errorf("Prune error = %q, want undeclared environment error", err)
	}
}

// TestPrunePreservesMultilineBlockScalars verifies literal and folded multiline
// scalars with internal blank lines resolve to identical values before and
// after pruning.
func TestPrunePreservesMultilineBlockScalars(t *testing.T) {
	t.Parallel()

	declared := []string{"development", "production"}
	src := "literal_strip:\n" +
		"  development: unused\n" +
		"  production: |-\n" +
		"    first\n\n" +
		"    second\n\n" +
		"literal_keep:\n" +
		"  development: unused\n" +
		"  production: |+\n" +
		"    alpha\n\n" +
		"    beta\n\n" +
		"literal_keep_before_pruned:\n" +
		"  production: |+\n" +
		"    alpha\n\n" +
		"    beta\n\n" +
		"  development: unused\n\n\n" +
		"folded_strip:\n" +
		"  development: unused\n" +
		"  production: >-\n" +
		"    para one\n\n" +
		"    para two\n\n" +
		"folded_keep:\n" +
		"  production: >+\n" +
		"    first\n\n" +
		"    second\n\n" +
		"  development: unused\n\n\n" +
		"folded_indented:\n" +
		"  development: unused\n" +
		"  production: >-\n" +
		"    intro\n" +
		"      detail\n" +
		"    outro\n\n" +
		"literal_leading_blank:\n" +
		"  development: unused\n" +
		"  production: |\n\n" +
		"    body\n"

	origSpecs, err := Parse([]byte(src), "ns.yaml", declared)
	if err != nil {
		t.Fatalf("Parse original: %v", err)
	}
	pruned, err := Prune([]byte(src), "ns.yaml", declared, []string{"production"})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	prunedSpecs, err := Parse(pruned, "ns.yaml", []string{"production"})
	if err != nil {
		t.Fatalf("Parse pruned: %v\n%s", err, pruned)
	}

	keys := []string{
		"LITERAL_STRIP",
		"LITERAL_KEEP",
		"LITERAL_KEEP_BEFORE_PRUNED",
		"FOLDED_STRIP",
		"FOLDED_KEEP",
		"FOLDED_INDENTED",
		"LITERAL_LEADING_BLANK",
	}
	for _, key := range keys {
		wantLeaf, _, ok := origSpecs[key].ResolveForEnv("production")
		if !ok {
			t.Fatalf("original missing %s", key)
		}
		gotLeaf, _, ok := prunedSpecs[key].ResolveForEnv("production")
		if !ok {
			t.Fatalf("pruned missing %s", key)
		}
		if got, want := gotLeaf.Literal(","), wantLeaf.Literal(","); got != want {
			t.Errorf("%s after Prune = %q, want %q\npruned:\n%s", key, got, want, pruned)
		}
	}
}
