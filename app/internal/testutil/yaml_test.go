package testutil_test

import (
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestYAML verifies dedenting, trailing newline normalization, and empty input
// handling for inline YAML blocks.
func TestYAML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty",
			input: "",
			want:  "",
		},
		{
			name:  "whitespace only",
			input: "\n\t  \n",
			want:  "",
		},
		{
			name: "indented block with nested keys",
			input: `
				environments: [development]
				projects:
				  app:
				    includes: [env/app]
			`,
			want: "environments: [development]\nprojects:\n  app:\n    includes: [env/app]\n",
		},
		{
			name: "preserves blank separator lines",
			input: `
				a: 1

				b: 2
			`,
			want: "a: 1\n\nb: 2\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := testutil.YAML(tt.input); got != tt.want {
				t.Errorf("YAML() = %q, want %q", got, tt.want)
			}
		})
	}
}
