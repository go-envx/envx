package namespace

import (
	"strings"
	"testing"
)

// TestSchemaTypesAndNoValueLeak verifies all 10 $type validators, bounds,
// pattern, enum, and per-item list validation without ever echoing the value.
func TestSchemaTypesAndNoValueLeak(t *testing.T) {
	t.Parallel()

	const secretVal = "SUPER_SECRET_OFFENDING_VALUE_999"
	tests := []struct {
		name      string
		schema    Schema
		valid     []string
		invalid   []string
		wantError string
	}{
		{
			name: "integer with bounds",
			schema: Schema{
				Type: TypeInteger, HasMin: true, MinRaw: "1", HasMax: true, MaxRaw: "10",
			},
			valid:     []string{"1", "5", "10"},
			invalid:   []string{"0", "11", "3.5", secretVal},
			wantError: "must be",
		},
		{
			name: "float finite",
			schema: Schema{
				Type: TypeFloat, HasMin: true, MinRaw: "0.5", HasMax: true, MaxRaw: "2.5",
			},
			valid:     []string{"0.5", "1.25", "2.5"},
			invalid:   []string{"NaN", "Inf", "-Inf", "0.1", "3.0", secretVal},
			wantError: "must be",
		},
		{
			name:      "boolean",
			schema:    Schema{Type: TypeBoolean},
			valid:     []string{"true", "false", "1", "0"},
			invalid:   []string{"yes", "TRUE", "2", secretVal},
			wantError: "must be a valid boolean",
		},
		{
			name: "duration with bounds",
			schema: Schema{
				Type: TypeDuration, HasMin: true, MinRaw: "1s", HasMax: true, MaxRaw: "1m",
			},
			valid:     []string{"1s", "30s", "1m"},
			invalid:   []string{"500ms", "2m", "soon", secretVal},
			wantError: "must be",
		},
		{
			name:      "port",
			schema:    Schema{Type: TypePort},
			valid:     []string{"1", "80", "65535"},
			invalid:   []string{"0", "65536", "-1", secretVal},
			wantError: "must be a valid port",
		},
		{
			name:   "url",
			schema: Schema{Type: TypeURL},
			valid: []string{
				"https://example.com/path",
				"https://[::1]:443/path",
				"postgres://user:pass@localhost:5432/db",
			},
			invalid: []string{
				"/relative/path",
				"example.com",
				"http://",
				"https://:443",
				"https://:",
				"https://[]",
				secretVal,
			},
			wantError: "must be a valid url",
		},
		{
			name:      "json",
			schema:    Schema{Type: TypeJSON},
			valid:     []string{`{"a":1}`, `[1,2]`, `"str"`, `true`},
			invalid:   []string{`{invalid`, secretVal},
			wantError: "must be valid json",
		},
		{
			name:   "email bare RFC 5322",
			schema: Schema{Type: TypeEmail},
			valid: []string{
				"alice@example.com",
				"dev+tag@sub.example.org",
				`"first last"@example.com`,
				`"a(b)"@example.com`,
				`"alice"@example.com`,
				`"a<b"@example.com`,
				`"a\"b"@example.com`,
				`"a@b"@example.com`,
			},
			invalid: []string{
				"Alice <alice@example.com>",
				`"Alice" <alice@example.com>`,
				"<alice@example.com>",
				`<"alice"@example.com>`,
				" alice@example.com ",
				"alice@example.com (Alice)",
				"alice@example.com ()",
				`"alice"@example.com ()`,
				`"alice"@example.com (Alice)`,
				"not-an-email",
				secretVal,
			},
			wantError: "must be a valid email address",
		},
		{
			name:      "ip",
			schema:    Schema{Type: TypeIP},
			valid:     []string{"127.0.0.1", "::1", "2001:db8::1"},
			invalid:   []string{"999.0.0.1", "localhost", secretVal},
			wantError: "must be a valid ip address",
		},
		{
			name: "string pattern and enum",
			schema: Schema{
				Type: TypeString, Pattern: `^[a-z]+$`, Enum: []string{"dev", "prod"},
			},
			valid:     []string{"dev", "prod"},
			invalid:   []string{"staging", "DEV", secretVal},
			wantError: "must ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := tt.schema
			if err := schema.compileAndValidate("test_var"); err != nil {
				t.Fatalf("compileAndValidate: %v", err)
			}
			for _, v := range tt.valid {
				if msg := schema.ValidateItem(v, true); msg != "" {
					t.Errorf("valid %q failed: %s", v, msg)
				}
			}
			for _, v := range tt.invalid {
				msg := schema.ValidateItem(v, true)
				if msg == "" {
					t.Errorf("invalid %q unexpectedly passed", v)
				}
				if !strings.Contains(msg, tt.wantError) {
					t.Errorf("invalid %q msg = %q, want %q", v, msg, tt.wantError)
				}
				if strings.Contains(msg, secretVal) {
					t.Errorf("validation error leaked secret value: %q", msg)
				}
			}
		})
	}
}
