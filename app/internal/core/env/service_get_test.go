package env

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// getFixture serves a namespace with a secret, a template, and a broken key.
func getFixture(t *testing.T, host ...string) (*Service, *fakeOpener) {
	t.Helper()
	namespaces := newFakeNamespaces().base(t, appInclude, `
		password: ${secret://db/password}
		host: db.local
		url: postgres://${HOST}:${PASSWORD}
		broken: ${secret://db/missing}
	`)
	opener := &fakeOpener{plaintext: map[string]string{"secret://db/password": "s3cr3t"}}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		HostEnvLookup:    hostOf(host...),
		NewValueResolver: opener.open,
	})
	return s, opener
}

// TestGet verifies masked and revealed reads of plain, secret, and
// templated values.
func TestGet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// key is the requested key.
		key string
		// reveal requests plaintext.
		reveal bool
		// want is the expected value.
		want string
	}{
		{key: "host", want: "db.local"},
		{key: "password", want: "${secret://db/password}"},
		{key: "password", reveal: true, want: "s3cr3t"},
		{key: "url", want: "postgres://${HOST}:${PASSWORD}"},
		{key: "url", reveal: true, want: "postgres://db.local:s3cr3t"},
	}
	for _, tt := range tests {
		s, opener := getFixture(t)
		got, err := s.Get(GetParams{Key: tt.key, Reveal: tt.reveal})
		if err != nil {
			t.Errorf("Get(%s, reveal=%v): %v", tt.key, tt.reveal, err)
			continue
		}
		if got.Value != tt.want || !strings.EqualFold(got.Key, tt.key) {
			t.Errorf("Get(%s, reveal=%v) = %+v, want %q", tt.key, tt.reveal, got, tt.want)
		}
		if opener.calls != 1 || opener.reveal != tt.reveal {
			t.Errorf("opener calls = %d reveal = %v", opener.calls, opener.reveal)
		}
	}
}

// TestGetFailures verifies missing keys and failing dependencies error without
// leaking values, while unrelated failures do not block.
func TestGetFailures(t *testing.T) {
	t.Parallel()

	s, _ := getFixture(t)
	if _, err := s.Get(GetParams{Key: "nope"}); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("Get(missing key) error = %v, want ErrKeyNotFound", err)
	}
	if _, err := s.Get(GetParams{Key: "broken", Reveal: true}); err == nil {
		t.Error("Get(broken, reveal) succeeded")
	}

	namespaces := newFakeNamespaces().base(t, appInclude, `
		password: ${secret://db/password}
		url: "${PASSWORD}"
		loop: "${LOOP}"
	`)
	opener := &fakeOpener{}
	failing := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: namespaces, NewValueResolver: opener.open,
	})
	_, err := failing.Get(GetParams{Key: "url", Reveal: true})
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("dependency error = %v", err)
	}
	_, err = failing.Get(GetParams{Key: "loop", Reveal: true})
	if !errors.Is(err, resolve.ErrCircularReference) {
		t.Errorf("cycle error = %v, want ErrCircularReference", err)
	}
}

// TestGetHostSelection verifies host overrides, overload, and that host-only
// keys are not readable.
func TestGetHostSelection(t *testing.T) {
	t.Parallel()

	s, _ := getFixture(t, "HOST=from-host", "HOST_ONLY=x")
	got, err := s.Get(GetParams{Key: "host"})
	if err != nil || got.Value != "from-host" || !got.Origin.Winner.IsHost() {
		t.Errorf("Get(host) = %+v, %v; want host winner", got, err)
	}
	if _, err := s.Get(GetParams{Key: "host_only"}); err == nil {
		t.Error("Get(host-only key) succeeded")
	}

	got, err = s.Get(GetParams{
		Options: workspace.Settings{Overload: ptr(true)},
		Key:     "host",
	})
	if err != nil || got.Value != "db.local" || got.Origin.Winner.IsHost() {
		t.Errorf("Get(host, overload) = %+v, %v; want file winner", got, err)
	}
}

// TestGetWithoutResolver verifies a nil opener leaves secret references masked and
// fails to reveal them.
func TestGetWithoutResolver(t *testing.T) {
	t.Parallel()

	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, "password: ${secret://db/x}"),
	})
	const want = "${secret://db/x}"
	if got, err := s.Get(GetParams{Key: "password"}); err != nil || got.Value != want {
		t.Errorf("masked Get = %q, %v; want %q", got.Value, err, want)
	}
	if got, err := s.Get(GetParams{Key: "password", Reveal: true}); err == nil {
		t.Errorf("revealed Get = %q, want an error", got.Value)
	}
}

// TestGetDependencyValidation verifies revealed Get validates transitive
// dependencies without blocking unrelated keys.
func TestGetDependencyValidation(t *testing.T) {
	t.Parallel()

	const yaml = `
		badport:
		  $internal: true
		  $type: port
		  $default: 70000
		endpoint: "localhost:${BADPORT}"
		unrelated: ok
	`
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, yaml),
	})

	_, err := s.Get(GetParams{Key: "endpoint", Reveal: true})
	if !errors.Is(err, resolve.ErrValidationFailed) {
		t.Fatalf("Get(endpoint, reveal) error = %v, want ErrValidationFailed", err)
	}
	if !strings.Contains(err.Error(), "badport (env/app.yaml:4)") ||
		strings.Contains(err.Error(), "70000") {
		t.Errorf("Get(endpoint, reveal) error = %q, want badport located without value", err)
	}

	got, err := s.Get(GetParams{Key: "unrelated", Reveal: true})
	if err != nil || got.Value != "ok" {
		t.Errorf("Get(unrelated, reveal) = %+v, %v; want ok", got, err)
	}

	// An invalid opaque host override on a dependency also fails validation.
	badHost := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, yaml),
		HostEnvLookup: hostOf("BADPORT=99999"),
	})
	_, err = badHost.Get(GetParams{Key: "endpoint", Reveal: true})
	if !errors.Is(err, resolve.ErrValidationFailed) ||
		strings.Contains(err.Error(), "99999") {
		t.Errorf(
			"Get(endpoint, bad host dep) error = %v, want ErrValidationFailed without value",
			err,
		)
	}

	// A valid host override on the dependency lets the dependent resolve.
	goodHost := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, yaml),
		HostEnvLookup: hostOf("BADPORT=8080"),
	})
	got, err = goodHost.Get(GetParams{Key: "endpoint", Reveal: true})
	if err != nil || got.Value != "localhost:8080" {
		t.Errorf("Get(endpoint, good host dep) = %+v, %v; want localhost:8080", got, err)
	}
}
