package filex

import (
	"path/filepath"
	"testing"
)

// TestResolvePath verifies relative paths resolve against the base and absolute
// paths remain rooted at their own location.
func TestResolvePath(t *testing.T) {
	t.Parallel()

	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	base := filepath.Join(root, "workspace")
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "relative",
			path: filepath.Join("data", "config.yaml"),
			want: filepath.Join(base, "data", "config.yaml"),
		},
		{
			name: "absolute",
			path: filepath.Join(
				root,
				"other",
				"store",
				"..",
				"config.yaml",
			),
			want: filepath.Join(
				root,
				"other",
				"config.yaml",
			),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := ResolvePath(base, test.path); got != test.want {
				t.Errorf("ResolvePath(%q, %q) = %q, want %q", base, test.path, got, test.want)
			}
		})
	}
}
