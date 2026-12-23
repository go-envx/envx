package testutil

import "github.com/go-envx/envx/v3/app/internal/lib/str"

// YAML dedents a raw YAML block literal and appends a single trailing newline.
// Empty or whitespace-only input returns an empty string.
func YAML(s string) string {
	dedented := str.Dedent(s)
	if dedented == "" {
		return ""
	}
	return dedented + "\n"
}
