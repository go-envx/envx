package namespace

import (
	"strings"
	"testing"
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
			name:    "unknown meta key with suggestion",
			yaml:    "port:\n  $require: true\n",
			wantSub: `did you mean "$required"?`,
		},
		{
			name:    "undeclared environment with suggestion",
			yaml:    "port:\n  developmnt: 3000\n",
			wantSub: `did you mean "development"?`,
		},
		{
			name:    "intra-file key collision",
			yaml:    "app-env: a\napp_env: b\n",
			wantSub: "key collision detected",
		},
		{
			name:    "nested prefix map rejected",
			yaml:    "db:\n  development:\n    host: localhost\n",
			wantSub: "must be a scalar or list of scalars",
		},
		{
			name:    "pattern unsupported on integer",
			yaml:    "port:\n  $type: integer\n  $pattern: '^[0-9]+$'\n",
			wantSub: `$pattern is not supported for $type "integer"`,
		},
		{
			name:    "invalid regex pattern",
			yaml:    "name:\n  $type: string\n  $pattern: '[unclosed'\n",
			wantSub: "invalid $pattern",
		},
		{
			name:    "min unsupported on string",
			yaml:    "name:\n  $type: string\n  $min: 1\n",
			wantSub: `$min is not supported for $type "string"`,
		},
		{
			name:    "max less than min",
			yaml:    "threads:\n  $type: integer\n  $min: 10\n  $max: 2\n",
			wantSub: "$max (2) must be >= $min (10)",
		},
		{
			name:    "enum forbidden on boolean",
			yaml:    "flag:\n  $type: boolean\n  $enum: [true, false]\n",
			wantSub: `$enum is not supported for $type "boolean"`,
		},
		{
			name:    "enum forbidden on json",
			yaml:    "cfg:\n  $type: json\n  $enum: ['{}']\n",
			wantSub: `$enum is not supported for $type "json"`,
		},
		{
			name:    "enum choice violates type",
			yaml:    "port:\n  $type: port\n  $enum: [80, 99999]\n",
			wantSub: "must be a valid port",
		},
		{
			name:    "enum choice violates bounds",
			yaml:    "workers:\n  $type: integer\n  $min: 1\n  $max: 8\n  $enum: [2, 16]\n",
			wantSub: "must be <= 8",
		},
		{
			name:    "unknown type with suggestion",
			yaml:    "port:\n  $type: interger\n",
			wantSub: `did you mean "integer"?`,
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
