package resolve

import (
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

// TestDeclareSelectsEnvironment verifies each variable takes its environment
// entry, then its default, and records the line and key path it came from.
func TestDeclareSelectsEnvironment(t *testing.T) {
	t.Parallel()

	declared := newFixture(`
		host:
		  $default: localhost
		  prod: db.internal
		log-level: info
		only_dev:
		  dev: x
	`).declare(t, DeclareParams{Environment: "prod"})

	const path = "/ws/env/app.yaml"
	tests := []struct {
		key    string
		text   string
		source Source
	}{
		{"HOST", "db.internal", Source{Path: path, Key: "host.prod", Line: 3}},
		{"LOG_LEVEL", "info", Source{Path: path, Key: "log-level", Line: 4}},
		{"ONLY_DEV", "", Source{Path: path, Key: "only_dev", Line: 5, Unset: true}},
	}
	for _, tt := range tests {
		got := find(t, declared, tt.key)
		if got.Literal() != tt.text || got.Origin.Winner != tt.source ||
			got.Present() == tt.source.Unset {
			t.Errorf("%s = %q from %+v (present %v), want %q from %+v", tt.key,
				got.Literal(), got.Origin.Winner, got.Present(), tt.text, tt.source)
		}
	}
	if got := find(t, declared, "LOG_LEVEL").Location.String(); got !=
		"log-level (env/app.yaml:4)" {
		t.Errorf("location = %q", got)
	}
}

// TestDefinitionsMerge verifies a later include replaces a variable as a whole,
// keeps the earlier one as shadowed, and is a conflict unless allowed.
func TestDefinitionsMerge(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		port:
		  $type: port
		  $default: 1
		  dev: 2
		kept: x
	`)
	f.files["env/web"] = "\nPORT: text\n"
	f.includes = append(f.includes, "env/web")

	_, err := f.open(t)
	const want = "namespace key conflict detected: " +
		"port (env/app.yaml:1) and PORT (env/web.yaml:2)"
	if !errors.Is(err, ErrNamespaceKeyConflict) || err.Error() != want {
		t.Errorf("Open = %v, want %q", err, want)
	}

	f.severities = map[string]string{"namespaceKeyConflict": "warn"}
	definitions, err := f.open(t)
	if err != nil {
		t.Fatalf("Open with a warning: %v", err)
	}
	specs := definitions.Specs()
	if len(specs) != 2 || specs["PORT"].Schema.Type != namespace.TypeString {
		t.Errorf("specs = %+v, want PORT replaced as a whole", specs)
	}
	port := find(t, f.declare(t, DeclareParams{}), "PORT")
	wantOrigin := Origin{
		Winner: Source{Path: "/ws/env/web.yaml", Key: "PORT", Line: 2},
		Shadowed: []Source{
			{Path: "/ws/env/app.yaml", Key: "port.dev", Line: 4},
		},
	}
	if !reflect.DeepEqual(port.Origin, wantOrigin) {
		t.Errorf("origin = %+v, want %+v", port.Origin, wantOrigin)
	}
}

// TestOpenFails verifies unreadable and invalid namespaces are fatal.
func TestOpenFails(t *testing.T) {
	t.Parallel()

	if _, err := newFixture("a-b: 1\na_b: 2").open(t); !errors.Is(
		err, namespace.ErrKeyCollision,
	) {
		t.Errorf("collision error = %v, want ErrKeyCollision", err)
	}
	f := newFixture("")
	f.includes = []string{"env/missing"}
	if _, err := f.open(t); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file error = %v, want ErrNotExist", err)
	}
}

// TestDeclareHost verifies host values are matched by exported key and win
// unless overloaded or ignored, and that every choice keeps the other source.
func TestDeclareHost(t *testing.T) {
	t.Parallel()

	const localEnv = "/ws/envx.local.env"
	yaml := Source{Path: "/ws/env/app.yaml", Key: "host", Line: 1}
	process := Source{Key: "WEB_HOST", Kind: SourceProcess}
	file := Source{Path: localEnv, Key: "WEB_HOST", Kind: SourceLocalEnv}
	tests := []struct {
		name string
		// file is the local env file the host value is read from, if any.
		file     string
		overload bool
		ignore   bool
		text     string
		origin   Origin
		location string
	}{
		{
			name: "process wins", text: "host-value",
			origin:   Origin{Winner: process, Shadowed: []Source{yaml}},
			location: "host (env/app.yaml:1, set by WEB_HOST in the process environment)",
		},
		{
			name: "local file wins", file: localEnv, text: "host-value",
			origin:   Origin{Winner: file, Shadowed: []Source{yaml}},
			location: "host (env/app.yaml:1, set by WEB_HOST in envx.local.env)",
		},
		{
			name: "overload", overload: true, text: "yaml-value",
			origin:   Origin{Winner: yaml, Shadowed: []Source{process}},
			location: "host (env/app.yaml:1, exported as WEB_HOST)",
		},
		{
			name: "ignored", ignore: true, text: "yaml-value",
			origin:   Origin{Winner: yaml, Shadowed: []Source{}},
			location: "host (env/app.yaml:1, exported as WEB_HOST)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture("host: yaml-value")
			f.settings = workspace.Settings{Prefix: ptr("web_"), Overload: &tt.overload}
			definitions, err := f.open(t)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			declaration := definitions.declaration(
				"HOST", "dev", newSettings(f.settings, f.settings, f.settings),
			)
			if !tt.ignore {
				declaration.applyHost(
					hostenv.Var{Value: "host-value", File: tt.file}, tt.overload, "/ws",
				)
			}
			if declaration.Literal() != tt.text ||
				!reflect.DeepEqual(declaration.Origin, tt.origin) {
				t.Errorf("declaration = %q from %+v, want %q from %+v",
					declaration.Literal(), declaration.Origin, tt.text, tt.origin)
			}
			if got := declaration.Location.String(); got != tt.location {
				t.Errorf("location = %q, want %q", got, tt.location)
			}
		})
	}
}

// TestDeclaredHostValues verifies host-only variables exclude declared keys, a
// host value is ignored on request, and the fallback becomes the winner.
func TestDeclaredHostValues(t *testing.T) {
	t.Parallel()

	f := newFixture("host: yaml", "HOST=process", "OTHER=x")
	f.settings.Overload = ptr(true)
	declared := f.declare(t, DeclareParams{})
	if got := declared.HostOnly(); !maps.Equal(got, map[string]string{"OTHER": "x"}) {
		t.Errorf("HostOnly = %v, want only OTHER", got)
	}
	text, origin, ok := declared.HostFallback(find(t, declared, "HOST"))
	if !ok || text != "process" || !origin.Winner.IsHost() ||
		len(origin.Shadowed) != 1 || origin.Shadowed[0].IsHost() {
		t.Errorf("HostFallback = %q from %+v (%v)", text, origin, ok)
	}

	f.settings.Overload = nil
	ignored := find(t, f.declare(t, DeclareParams{IgnoreHostOverrides: true}), "HOST")
	if ignored.Literal() != "yaml" {
		t.Errorf("literal ignoring the host = %q, want yaml", ignored.Literal())
	}
}

// TestSettingsExport verifies affixes are uppercased and joined once.
func TestSettingsExport(t *testing.T) {
	t.Parallel()

	got := []string{
		settings{}.export("HOST"),
		settings{prefix: "app_", suffix: "_v2"}.export("HOST"),
	}
	if want := []string{"HOST", "APP_HOST_V2"}; !slices.Equal(got, want) {
		t.Errorf("export = %v, want %v", got, want)
	}
}
