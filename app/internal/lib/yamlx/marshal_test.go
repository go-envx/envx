package yamlx_test

import (
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"github.com/go-envx/envx/v3/app/internal/testutil"
	"gopkg.in/yaml.v3"
)

// TestMarshalPreservesIndentAndComments verifies encoding a parsed node tree
// keeps its comments and applies the requested indentation width.
func TestMarshalPreservesIndentAndComments(t *testing.T) {
	t.Parallel()

	var doc yaml.Node
	if err := yaml.Unmarshal(
		[]byte(testutil.YAML(`
			root:
			  # keep me
			  child: value
		`)),
		&doc,
	); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	out, err := yamlx.Marshal(&doc, 4)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	got := string(out)
	if !strings.Contains(got, "# keep me") {
		t.Errorf("Marshal() dropped comment:\n%s", got)
	}
	if !strings.Contains(got, "\n    child: value") {
		t.Errorf("Marshal() did not apply 4-space indent:\n%s", got)
	}
}
