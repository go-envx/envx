package env

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
)

// diffFixture serves two environments whose secrets share a plaintext; opener
// records any resolver opened.
func diffFixture(t *testing.T, host ...string) (*Service, *fakeOpener) {
	t.Helper()
	namespaces := newFakeNamespaces().base(t, appInclude, `
		host:
		  $default: db.local
		  production: prod.local
		removed:
		  $default: gone
		  production: ~
		token:
		  $default: ${secret://dev/token}
		  production: ${secret://prod/token}
		added:
		  production: new
	`)
	opener := &fakeOpener{plaintext: map[string]string{
		"secret://dev/token":  "same",
		"secret://prod/token": "same",
	}}
	return newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		HostEnvLookup:    hostOf(host...),
		NewValueResolver: opener.open,
	}), opener
}

// changeKeys summarizes a diff as sorted key:kind strings.
func changeKeys(result DiffResult) string {
	var out []string
	for kind, changes := range map[string][]Change{
		"added":   result.Added,
		"removed": result.Removed,
		"changed": result.Changed,
	} {
		for _, c := range changes {
			out = append(out, c.Key+":"+kind)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// TestDiff verifies diffs compare declarations without opening a resolver.
func TestDiff(t *testing.T) {
	t.Parallel()

	s, opener := diffFixture(t)
	result, err := s.Diff(DiffParams{
		EnvironmentA: "development", EnvironmentB: "production",
	})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	want := "ADDED:added HOST:changed REMOVED:changed TOKEN:changed"
	if got := changeKeys(result); got != want {
		t.Errorf("Diff = %s, want %s", got, want)
	}
	if opener.calls != 0 {
		t.Errorf("resolver opened %d times, want 0", opener.calls)
	}
}

// TestDiffValues verifies changes carry each side's declared literal.
func TestDiffValues(t *testing.T) {
	t.Parallel()

	s, _ := diffFixture(t)
	result, err := s.Diff(DiffParams{EnvironmentB: "production"})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	byKey := make(map[string]Change)
	for _, c := range result.Changed {
		byKey[c.Key] = c
	}
	if host := byKey["HOST"]; host.Before != "db.local" || host.After != "prod.local" {
		t.Errorf("HOST change = %+v", host)
	}
	token := byKey["TOKEN"]
	if token.Before != "${secret://dev/token}" || token.After != "${secret://prod/token}" {
		t.Errorf("TOKEN change = %+v", token)
	}
	if len(result.Added) != 1 || result.Added[0].After != "new" {
		t.Errorf("Added = %+v", result.Added)
	}
}

// TestDiffIgnoresHost verifies host values hide neither a changed key nor one
// that only one environment sets.
func TestDiffIgnoresHost(t *testing.T) {
	t.Parallel()

	params := DiffParams{EnvironmentB: "production"}
	s, _ := diffFixture(t)
	want, err := s.Diff(params)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	pinned, _ := diffFixture(t, "HOST=pinned", "ADDED=pinned")
	got, err := pinned.Diff(params)
	if err != nil {
		t.Fatalf("Diff with host values: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff with host values = %+v, want %+v", got, want)
	}
}

// TestDiffMalformedHostFile verifies a local env file that cannot be parsed does
// not fail a diff, which only compares namespaces.
func TestDiffMalformedHostFile(t *testing.T) {
	t.Parallel()

	host, _ := fileHostOf(t, `BROKEN="unfinished`)
	if _, err := host.All(); err == nil {
		t.Fatal("the local env file parsed, want it malformed")
	}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, `
			port:
			  development: 3000
			  production: 8080
		`),
		HostEnvLookup: host,
	})
	result, err := s.Diff(DiffParams{EnvironmentB: "production"})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if got, want := changeKeys(result), "PORT:changed"; got != want {
		t.Errorf("Diff = %s, want %s", got, want)
	}
}

// TestDiffFailures verifies undeclared environments are fatal and dangling
// secrets are not.
func TestDiffFailures(t *testing.T) {
	t.Parallel()

	s, _ := diffFixture(t)
	_, err := s.Diff(DiffParams{EnvironmentA: "staging", EnvironmentB: "production"})
	if !errors.Is(err, resolve.ErrEnvironmentNotDeclared) {
		t.Errorf("undeclared error = %v", err)
	}

	broken := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    newFakeNamespaces().base(t, appInclude, "token: ${secret://x/y}"),
		NewValueResolver: (&fakeOpener{}).open,
	})
	if _, err := broken.Diff(DiffParams{EnvironmentB: "production"}); err != nil {
		t.Errorf("diff with dangling secret: %v", err)
	}
}

// TestDiffReadsNamespacesOnce verifies a diff reads each namespace once for
// both sides.
func TestDiffReadsNamespacesOnce(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, "host: a")
	s := newService(t, testWorkspace(), Dependencies{EnvNamespaces: namespaces})
	if _, err := s.Diff(DiffParams{
		EnvironmentA: "development", EnvironmentB: "production",
	}); err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if namespaces.reads != 1 {
		t.Errorf("reads = %d, want 1", namespaces.reads)
	}
}
