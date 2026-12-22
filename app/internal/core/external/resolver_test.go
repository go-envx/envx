package external_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/external"
	"github.com/go-envx/envx/v3/app/internal/core/value"
)

// newResolver builds a resolver over passthrough with the given providers.
func newResolver(
	t *testing.T, reveal bool, providers ...*fakeProvider,
) *external.Resolver {
	t.Helper()
	registrations := make([]external.Registration, len(providers))
	for i, p := range providers {
		registrations[i] = external.Registration{Provider: p, Timeout: shortTimeout}
	}
	r, err := external.NewResolver(external.ResolverParams{
		Next:      passthrough{},
		Reveal:    reveal,
		Providers: registrations,
	})
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	return r
}

// TestNewResolverRejectsInvalidProviders verifies NewResolver rejects nil,
// unknown, and duplicate provider registrations.
func TestNewResolverRejectsInvalidProviders(t *testing.T) {
	t.Parallel()

	tests := map[string][]external.Registration{
		"nil provider": {{}},
		"unknown":      {{Provider: &fakeProvider{scheme: "vault"}}},
		"duplicate": {
			{Provider: &fakeProvider{scheme: "op"}},
			{Provider: &fakeProvider{scheme: "op"}},
		},
	}
	for name, registrations := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := external.NewResolver(external.ResolverParams{
				Next:      passthrough{},
				Providers: registrations,
			})
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestResolveMasksWithoutFetching verifies a masking resolver returns
// canonical references without calling providers.
func TestResolveMasksWithoutFetching(t *testing.T) {
	t.Parallel()

	op := &fakeProvider{scheme: "op", values: map[string]string{"v/i/f": "pw"}}
	r := newResolver(t, false, op)

	got, err := r.Resolve("op://v/i/f", "dev")
	if err != nil || got != "op://v/i/f" {
		t.Errorf("Resolve = %q, %v; want canonical reference", got, err)
	}
	eval := r.Evaluate("op://v/i/f", "dev")
	want := value.Evaluation{Kind: value.Secret, Value: "op://v/i/f"}
	if eval != want {
		t.Errorf("Evaluate = %+v, want %+v", eval, want)
	}
	if len(op.calls) != 0 {
		t.Errorf("provider called %v while masking", op.calls)
	}
}

// TestResolveRevealsAndCaches verifies a revealing resolver fetches once and
// caches the plaintext.
func TestResolveRevealsAndCaches(t *testing.T) {
	t.Parallel()

	op := &fakeProvider{scheme: "op", values: map[string]string{"v/i/f": "pw"}}
	r := newResolver(t, true, op)

	for range 2 {
		got, err := r.Resolve("op://v/i/f", "dev")
		if err != nil || got != "pw" {
			t.Fatalf("Resolve = %q, %v; want pw", got, err)
		}
	}
	eval := r.Evaluate("op://v/i/f", "dev")
	want := value.Evaluation{Kind: value.Secret, Value: "pw", Resolved: true}
	if eval != want {
		t.Errorf("Evaluate = %+v, want %+v", eval, want)
	}
	if !slices.Equal(op.calls, []string{"v/i/f"}) {
		t.Errorf("calls = %v, want one fetch", op.calls)
	}
}

// TestResolveCachesFailures verifies fetch errors are cached without retrying.
func TestResolveCachesFailures(t *testing.T) {
	t.Parallel()

	op := &fakeProvider{scheme: "op", err: errors.New("denied")}
	r := newResolver(t, true, op)

	if _, err := r.Resolve("op://v/i/f", "dev"); err == nil {
		t.Fatal("expected error")
	}
	eval := r.Evaluate("op://v/i/f", "dev")
	if eval.Diagnostic.Code != diagnostic.ExternalReferenceUnresolved || eval.Resolved {
		t.Errorf("Evaluate = %+v, want unresolved finding", eval)
	}
	if len(op.calls) != 1 {
		t.Errorf("calls = %v, want one fetch", op.calls)
	}
}

// TestResolveEmptyValueIsUnresolved verifies an empty fetched value returns
// ErrReferenceUnresolved.
func TestResolveEmptyValueIsUnresolved(t *testing.T) {
	t.Parallel()

	r := newResolver(t, true, &fakeProvider{
		scheme: "op", values: map[string]string{"v/i/f": ""},
	})
	if _, err := r.Resolve("op://v/i/f", "dev"); !errors.Is(
		err, external.ErrReferenceUnresolved,
	) {
		t.Errorf("err = %v, want ErrReferenceUnresolved", err)
	}
}

// TestResolveFailsFastAfterTimeout verifies a timed-out provider fails later
// fetches immediately without affecting other providers.
func TestResolveFailsFastAfterTimeout(t *testing.T) {
	t.Parallel()

	op := &fakeProvider{scheme: "op", block: true}
	bws := &fakeProvider{scheme: "bws", values: map[string]string{"id": "token"}}
	r := newResolver(t, true, op, bws)

	if _, err := r.Resolve("op://v/a/f", "dev"); !errors.Is(
		err, external.ErrProviderUnavailable,
	) {
		t.Fatalf("err = %v, want ErrProviderUnavailable", err)
	}
	eval := r.Evaluate("op://v/b/f", "dev")
	if eval.Diagnostic.Code != diagnostic.ExternalProviderUnavailable {
		t.Errorf("Evaluate = %+v, want unavailable finding", eval)
	}
	if len(op.calls) != 1 {
		t.Errorf("op calls = %v, want only the first", op.calls)
	}
	if got, err := r.Resolve("bws://id", "dev"); err != nil || got != "token" {
		t.Errorf("bws Resolve = %q, %v; want unaffected", got, err)
	}
}

// TestResolveInvalidReference verifies malformed references fail with
// ErrInvalidReference and an invalid-reference finding.
func TestResolveInvalidReference(t *testing.T) {
	t.Parallel()

	r := newResolver(t, true, &fakeProvider{scheme: "op"})
	if _, err := r.Resolve("op://v//f", "dev"); !errors.Is(
		err, external.ErrInvalidReference,
	) {
		t.Errorf("err = %v, want ErrInvalidReference", err)
	}
	eval := r.Evaluate("op://v//f", "dev")
	if eval.Diagnostic.Code != diagnostic.InvalidExternalReference ||
		eval.Kind != value.Secret {
		t.Errorf("Evaluate = %+v, want invalid finding", eval)
	}
}

// TestResolveQualifiesWithoutFetching verifies qualification errors fail
// before any provider fetch regardless of reveal mode.
func TestResolveQualifiesWithoutFetching(t *testing.T) {
	t.Parallel()

	for _, reveal := range []bool{false, true} {
		op := &fakeProvider{
			scheme:     "op",
			values:     map[string]string{"v/f": "pw"},
			qualifyErr: fmt.Errorf("%w: too short", external.ErrInvalidReference),
		}
		r := newResolver(t, reveal, op)

		if _, err := r.Resolve("op://v/f", "dev"); !errors.Is(
			err, external.ErrInvalidReference,
		) {
			t.Errorf("reveal %t: err = %v, want ErrInvalidReference", reveal, err)
		}
		eval := r.Evaluate("op://v/f", "dev")
		if eval.Diagnostic.Code != diagnostic.InvalidExternalReference || eval.Resolved {
			t.Errorf("reveal %t: Evaluate = %+v, want invalid finding", reveal, eval)
		}
		if len(op.calls) != 0 {
			t.Errorf("reveal %t: provider called %v", reveal, op.calls)
		}
	}
}

// TestResolveCachesByQualifiedReference verifies cache entries are keyed by
// qualified reference across environments.
func TestResolveCachesByQualifiedReference(t *testing.T) {
	t.Parallel()

	bws := &fakeProvider{scheme: "bws", scoped: true, values: map[string]string{
		"dev/KEY":  "dev-value",
		"prod/KEY": "prod-value",
	}}
	r := newResolver(t, true, bws)

	for _, env := range []string{"dev", "prod", "dev"} {
		got, err := r.Resolve("bws://KEY", env)
		if err != nil || got != env+"-value" {
			t.Errorf("Resolve(%s) = %q, %v; want %s-value", env, got, err, env)
		}
	}
	if want := []string{"dev/KEY", "prod/KEY"}; !slices.Equal(bws.calls, want) {
		t.Errorf("calls = %v, want %v", bws.calls, want)
	}
}

// TestResolveMasksReferenceAsWritten verifies masking preserves the written
// reference form rather than the qualified form.
func TestResolveMasksReferenceAsWritten(t *testing.T) {
	t.Parallel()

	bws := &fakeProvider{scheme: "bws", scoped: true}
	r := newResolver(t, false, bws)

	got, err := r.Resolve("bws://KEY#field", "dev")
	if err != nil || got != "bws://KEY#field" {
		t.Errorf("Resolve = %q, %v; want reference as written", got, err)
	}
	if eval := r.Evaluate("bws://KEY#field", "dev"); eval.Value != "bws://KEY#field" {
		t.Errorf("Evaluate = %+v, want reference as written", eval)
	}
}

// TestEvaluateProviderRejectedReference verifies provider-returned
// ErrInvalidReference maps to InvalidExternalReference.
func TestEvaluateProviderRejectedReference(t *testing.T) {
	t.Parallel()

	r := newResolver(t, true, &fakeProvider{
		scheme: "bws", err: fmt.Errorf("%w: bare key", external.ErrInvalidReference),
	})
	eval := r.Evaluate("bws://KEY", "dev")
	if eval.Diagnostic.Code != diagnostic.InvalidExternalReference {
		t.Errorf("Evaluate = %+v, want invalid finding", eval)
	}
}

// TestResolveEscapedReference verifies a leading backslash treats a reference
// as a literal config value.
func TestResolveEscapedReference(t *testing.T) {
	t.Parallel()

	op := &fakeProvider{scheme: "op"}
	r := newResolver(t, true, op)

	got, err := r.Resolve(`\op://v/i/f`, "dev")
	if err != nil || got != "op://v/i/f" {
		t.Errorf("Resolve = %q, %v; want literal", got, err)
	}
	eval := r.Evaluate(`\op://v/i/f`, "dev")
	want := value.Evaluation{Kind: value.Config, Value: "op://v/i/f", Resolved: true}
	if eval != want {
		t.Errorf("Evaluate = %+v, want %+v", eval, want)
	}
	if len(op.calls) != 0 {
		t.Errorf("provider called %v for a literal", op.calls)
	}
}

// TestResolveUndeclaredProvider verifies references to undeclared providers are
// rejected whether or not revealing, while an escaped one is literal text.
func TestResolveUndeclaredProvider(t *testing.T) {
	t.Parallel()

	for _, reveal := range []bool{false, true} {
		r := newResolver(t, reveal, &fakeProvider{scheme: "op"})

		got, err := r.Resolve("bws://id", "dev")
		if err == nil || got != "" || !strings.Contains(err.Error(), `"bws" provider`) {
			t.Errorf("Resolve = %q, %v; want an error naming bws", got, err)
		}
		eval := r.Evaluate("bws://id", "dev")
		if eval.Kind != value.Secret || eval.Resolved ||
			eval.Diagnostic.Code != diagnostic.ExternalProviderNotEnabled {
			t.Errorf("Evaluate = %+v, want an unresolved not-enabled secret", eval)
		}

		got, err = r.Resolve(`\bws://id`, "dev")
		if err != nil || got != "bws://id" {
			t.Errorf("Resolve(escaped) = %q, %v; want literal", got, err)
		}
		want := value.Evaluation{Kind: value.Config, Value: "bws://id", Resolved: true}
		if eval := r.Evaluate(`\bws://id`, "dev"); eval != want {
			t.Errorf("Evaluate(escaped) = %+v, want %+v", eval, want)
		}
		if eval := r.Evaluate("plain", "dev"); !eval.Diagnostic.IsZero() {
			t.Errorf("plain value diagnosed: %+v", eval)
		}
	}
}
