package yamlx_test

import (
	"errors"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"github.com/go-envx/envx/v3/app/internal/testutil"
	"gopkg.in/yaml.v3"
)

// TestParse verifies YAML AST parsing, duplicate-key rejection, and
// trailing-document rejection.
func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		yamlData  string
		wantErr   bool
		errTarget error
		validate  func(t *testing.T, node *yaml.Node)
	}{
		{
			name:     "empty input",
			yamlData: "",
			validate: func(t *testing.T, node *yaml.Node) {
				if node == nil || node.Kind != yaml.DocumentNode {
					t.Fatalf("expected DocumentNode, got %v", node)
				}
			},
		},
		{
			name:     "comment only",
			yamlData: "# just a comment\n",
			validate: func(t *testing.T, node *yaml.Node) {
				if node == nil || node.Kind != yaml.DocumentNode {
					t.Fatalf("expected DocumentNode, got %v", node)
				}
			},
		},
		{
			name: "valid single mapping document",
			yamlData: testutil.YAML(`
				key: value
				number: 42
			`),
			validate: func(t *testing.T, node *yaml.Node) {
				if node == nil || node.Kind != yaml.DocumentNode {
					t.Fatalf("expected DocumentNode, got %v", node)
				}
				if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
					t.Fatalf("expected mapping root, got %v", node.Content)
				}
			},
		},
		{
			name: "trailing document rejected",
			yamlData: testutil.YAML(`
				doc1: true
				---
				doc2: false
			`),
			wantErr:   true,
			errTarget: yamlx.ErrTrailingDocument,
		},
		{
			name: "duplicate key at top level rejected",
			yamlData: testutil.YAML(`
				key: first
				key: second
			`),
			wantErr:   true,
			errTarget: yamlx.ErrDuplicateKey,
		},
		{
			name: "duplicate key nested mapping rejected",
			yamlData: testutil.YAML(`
				parent:
				  child1: val1
				  nested:
				    dup: 1
				    dup: 2
			`),
			wantErr:   true,
			errTarget: yamlx.ErrDuplicateKey,
		},
		{
			name: "duplicate key in sequence mapping rejected",
			yamlData: testutil.YAML(`
				items:
				  - id: 1
				    id: 2
			`),
			wantErr:   true,
			errTarget: yamlx.ErrDuplicateKey,
		},
		{
			name: "duplicate key via alias rejected",
			yamlData: testutil.YAML(`
				alias_case:
				  &target dev: first
				  *target : second
			`),
			wantErr:   true,
			errTarget: yamlx.ErrDuplicateKey,
		},
		{
			name:     "syntax error",
			yamlData: "key: [unclosed\n",
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			node, err := yamlx.Parse([]byte(tc.yamlData))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errTarget != nil && !errors.Is(err, tc.errTarget) {
					t.Fatalf("expected error wrapping %v, got %v", tc.errTarget, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.validate != nil {
				tc.validate(t, node)
			}
		})
	}
}
