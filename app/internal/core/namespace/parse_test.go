package namespace

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestParseValidation verifies parse-time validation of flat keys, $ metadata
// keys, declared environments, and type-bounded schema constraints.
func TestParseValidation(t *testing.T) {
	t.Parallel()

	envs := []string{"development", "production"}
	tests := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name: "unknown meta key with suggestion",
			yaml: testutil.YAML(`
				port:
				  $require: true
			`),
			wantSub: `did you mean "$required"?`,
		},
		{
			name: "undeclared environment with suggestion",
			yaml: testutil.YAML(`
				port:
				  developmnt: 3000
			`),
			wantSub: `did you mean "development"?`,
		},
		{
			name: "intra-file key collision",
			yaml: testutil.YAML(`
				app-env: a
				app_env: b
			`),
			wantSub: "key collision detected",
		},
		{
			name: "nested prefix map rejected",
			yaml: testutil.YAML(`
				db:
				  development:
				    host: localhost
			`),
			wantSub: "must be a scalar or list of scalars",
		},
		{
			name: "pattern unsupported on integer",
			yaml: testutil.YAML(`
				port:
				  $type: integer
				  $pattern: '^[0-9]+$'
			`),
			wantSub: `$pattern is not supported for $type "integer"`,
		},
		{
			name: "invalid regex pattern",
			yaml: testutil.YAML(`
				name:
				  $type: string
				  $pattern: '[unclosed'
			`),
			wantSub: "invalid $pattern",
		},
		{
			name: "min unsupported on string",
			yaml: testutil.YAML(`
				name:
				  $type: string
				  $min: 1
			`),
			wantSub: `$min is not supported for $type "string"`,
		},
		{
			name: "max less than min",
			yaml: testutil.YAML(`
				threads:
				  $type: integer
				  $min: 10
				  $max: 2
			`),
			wantSub: "$max (2) must be >= $min (10)",
		},
		{
			name: "enum forbidden on boolean",
			yaml: testutil.YAML(`
				flag:
				  $type: boolean
				  $enum: [true, false]
			`),
			wantSub: `$enum is not supported for $type "boolean"`,
		},
		{
			name: "enum forbidden on json",
			yaml: testutil.YAML(`
				cfg:
				  $type: json
				  $enum: ['{}']
			`),
			wantSub: `$enum is not supported for $type "json"`,
		},
		{
			name: "enum choice violates type",
			yaml: testutil.YAML(`
				port:
				  $type: port
				  $enum: [80, 99999]
			`),
			wantSub: "must be a valid port",
		},
		{
			name: "enum choice violates bounds",
			yaml: testutil.YAML(`
				workers:
				  $type: integer
				  $min: 1
				  $max: 8
				  $enum: [2, 16]
			`),
			wantSub: "must be <= 8",
		},
		{
			name: "unknown type with suggestion",
			yaml: testutil.YAML(`
				port:
				  $type: interger
			`),
			wantSub: `did you mean "integer"?`,
		},
		{
			name: "empty type rejected",
			yaml: testutil.YAML(`
				first:
				  $type: ""
			`),
			wantSub: `unknown $type ""`,
		},
		{
			name: "empty pattern rejected on incompatible type",
			yaml: testutil.YAML(`
				second:
				  $type: integer
				  $pattern: ""
			`),
			wantSub: `$pattern is not supported for $type "integer"`,
		},
		{
			name: "empty pattern rejected on string",
			yaml: testutil.YAML(`
				third:
				  $type: string
				  $pattern: ""
			`),
			wantSub: "$pattern must not be empty",
		},
		{
			name: "duplicate environment key via alias rejected",
			yaml: testutil.YAML(`
				port:
				  &env_key development: 3000
				  *env_key : 4000
			`),
			wantSub: "duplicate mapping key",
		},
		{
			name: "duplicate metadata key via alias rejected",
			yaml: testutil.YAML(`
				port:
				  &meta_key $required: true
				  *meta_key : false
			`),
			wantSub: "duplicate mapping key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tt.yaml), "env/app.yaml", envs)
			if err == nil {
				t.Fatal("expected parse error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("err = %q, want substring %q", err.Error(), tt.wantSub)
			}
		})
	}
}

// TestParseKeyNames verifies only keys that normalize to portable environment
// variable names are accepted.
func TestParseKeyNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		want string
	}{
		{name: "equals", yaml: `"review=other": x`},
		{name: "NUL", yaml: `"a\0b": x`},
		{name: "trailing newline", yaml: `"port\n": x`},
		{name: "space", yaml: `"my port": x`},
		{name: "dot", yaml: `db.host: x`},
		{name: "leading digit", yaml: `2fa: x`},
		{name: "non-ASCII letter that uppercases to ASCII", yaml: `ſecret: x`},
		{name: "merge key", yaml: `<<: x`},
		{name: "hyphen, digit, mixed case", yaml: `Log-level_2: x`, want: "LOG_LEVEL_2"},
		{name: "leading underscore", yaml: `_port: x`, want: "_PORT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			specs, err := Parse([]byte(tt.yaml), "env/app.yaml", []string{"production"})
			if tt.want == "" {
				if !errors.Is(err, ErrInvalidKey) {
					t.Errorf("err = %v, want ErrInvalidKey", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if _, ok := specs[tt.want]; !ok {
				t.Errorf("specs = %v, want key %q", specs, tt.want)
			}
		})
	}
}

// TestParseEnumErrorDoesNotEchoValue verifies parse-time $enum validation
// failures never include the offending choice value.
func TestParseEnumErrorDoesNotEchoValue(t *testing.T) {
	t.Parallel()

	const marker = "secret-enum-marker-xyz"
	src := testutil.YAML(`
		port:
		  $type: port
		  $enum: [80, secret-enum-marker-xyz]
	`)
	_, err := Parse([]byte(src), "env/app.yaml", []string{"production"})
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
	if !strings.Contains(err.Error(), "$enum[1]") ||
		!strings.Contains(err.Error(), "must be a valid port") {
		t.Errorf("err = %q, want $enum[1] port constraint message", err.Error())
	}
	if strings.Contains(err.Error(), marker) {
		t.Errorf("err = %q, must not echo offending value %q", err.Error(), marker)
	}
}
