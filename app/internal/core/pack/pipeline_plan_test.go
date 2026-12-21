package pack

import (
	"maps"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/env/namespace"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestAssignProjectNames verifies stems come from each include's final
// segment and collide-free stems are assigned in include order.
func TestAssignProjectNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		includes []includeFiles
		want     map[string]string
	}{
		{
			name: "final segments",
			includes: []includeFiles{
				{rel: "env/postgres", file: "x"},
				{rel: "apps/api/env/api", file: "x"},
				{rel: "../outside", file: "x"},
			},
			want: map[string]string{
				"env/postgres":     "postgres",
				"apps/api/env/api": "api",
				"../outside":       "outside",
			},
		},
		{
			name: "shared final segment",
			includes: []includeFiles{
				{rel: "env/app", file: "x"},
				{rel: "svc/app", file: "x"},
			},
			want: map[string]string{"env/app": "app", "svc/app": "app-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := assignProjectNames(tt.includes)
			if err != nil {
				t.Fatalf("assignProjectNames: %v", err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("names = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAssignProjectDirs verifies directories use sanitized project names,
// avoid reserved root names, and disambiguate sanitized collisions in order.
func TestAssignProjectDirs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		projects []string
		reserved []string
		want     map[string]string
	}{
		{
			name:     "safe names",
			projects: []string{"api", "web"},
			want:     map[string]string{"api": "api", "web": "web"},
		},
		{
			name:     "reserved names",
			projects: []string{"envx", "secrets"},
			reserved: []string{"envx.yaml", "envx", "envx.secrets.yaml", "secrets"},
			want:     map[string]string{"envx": "envx-2", "secrets": "secrets-2"},
		},
		{
			name:     "sanitized collision",
			projects: []string{"a/b", "a:b"},
			want:     map[string]string{"a/b": "a_b", "a:b": "a_b-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			projects := make([]project, len(tt.projects))
			for i, name := range tt.projects {
				projects[i] = project{name: name}
			}
			got, err := assignProjectDirs(projects, tt.reserved)
			if err != nil {
				t.Fatalf("assignProjectDirs: %v", err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("dirs = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPlanRejectsOverlongNames verifies names beyond the filename limit fail
// clearly rather than produce invalid paths.
func TestPlanRejectsOverlongNames(t *testing.T) {
	t.Parallel()
	_, err := assignProjectNames(
		[]includeFiles{{rel: "env/" + strings.Repeat("a", 260), file: "x"}},
	)
	if err == nil || !strings.Contains(err.Error(), "filename limit") {
		t.Errorf("assignProjectNames err = %v, want a filename-limit error", err)
	}
	_, err = assignProjectDirs([]project{{name: strings.Repeat("p", 300)}}, nil)
	if err == nil || !strings.Contains(err.Error(), "filename limit") {
		t.Errorf("assignProjectDirs err = %v, want a filename-limit error", err)
	}
}

// FuzzSanitizeDirName verifies every project name becomes one safe, non-empty
// path component that cannot escape the bundle root.
func FuzzSanitizeDirName(f *testing.F) {
	for _, seed := range []string{"api", "a/b", "../escape", "..", ".", "", "a__b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := sanitizeDirName(name)
		if got == "" || strings.Contains(got, "__") ||
			strings.ContainsFunc(got, func(r rune) bool {
				return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
					(r < '0' || r > '9') && r != '-' && r != '_'
			}) {
			t.Errorf("sanitizeDirName(%q) = %q, want one safe component", name, got)
		}
	})
}

// TestSanitizeDirName verifies representative mappings.
func TestSanitizeDirName(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"api":       "api",
		"api-svc_1": "api-svc_1",
		"../escape": "_escape",
		"":          "project",
		"a...b":     "a_b",
		"a_-_b":     "a_-_b",
	}
	for in, want := range cases {
		if got := sanitizeDirName(in); got != want {
			t.Errorf("sanitizeDirName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPruneNamespaceResolvesDanglingAliases verifies pruning resolves aliases
// whose anchors live in removed environment entries while keeping retained
// anchors intact.
func TestPruneNamespaceResolvesDanglingAliases(t *testing.T) {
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

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pruned, err := pruneNamespace([]byte(tt.source), "ns.yaml", tt.selected)
			if err != nil {
				t.Fatalf("pruneNamespace: %v", err)
			}
			specs, err := namespace.Parse(pruned, "ns.yaml", tt.selected)
			if err != nil {
				t.Fatalf("namespace.Parse on pruned output failed: %v\n%s", err, pruned)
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
