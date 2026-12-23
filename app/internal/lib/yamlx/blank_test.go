package yamlx_test

import (
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
)

// TestPreserveBlankLinesReinsertsSeparators verifies blank runs from the original
// are restored before the matching content lines in the rendered output.
func TestPreserveBlankLinesReinsertsSeparators(t *testing.T) {
	t.Parallel()

	original := "users:\n  alice: 100\n\n  bob: 200\n\n" +
		"metadata:\n  env:\n    region: us-east\n"
	rendered := "users:\n  alice: 100\n  bob: 200\n" +
		"metadata:\n  env:\n    region: us-east\n"

	got := string(yamlx.PreserveBlankLines([]byte(original), []byte(rendered)))
	if got != original {
		t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, original)
	}
}

// TestPreserveBlankLinesKeepsConsecutiveRuns verifies a run of multiple blank
// lines is restored in full.
func TestPreserveBlankLinesKeepsConsecutiveRuns(t *testing.T) {
	t.Parallel()

	original := "a: 1\n\n\nb: 2\n"
	rendered := "a: 1\nb: 2\n"

	got := string(yamlx.PreserveBlankLines([]byte(original), []byte(rendered)))
	if got != original {
		t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, original)
	}
}

// TestPreserveBlankLinesDropsRemovedAnchors verifies a blank line attached to a
// line that no longer exists is not reinserted, while separators before surviving
// lines are preserved.
func TestPreserveBlankLinesDropsRemovedAnchors(t *testing.T) {
	t.Parallel()

	original := "a: 1\n\nb: 2\n\nc: 3\n"
	rendered := "a: 1\nc: 3\n"
	want := "a: 1\n\nc: 3\n"

	got := string(yamlx.PreserveBlankLines([]byte(original), []byte(rendered)))
	if got != want {
		t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, want)
	}
}

// TestPreserveBlankLinesIgnoresAddedLines verifies content added during the edit
// receives no separator and does not disturb later matches.
func TestPreserveBlankLinesIgnoresAddedLines(t *testing.T) {
	t.Parallel()

	original := "a: 1\n\nb: 2\n"
	rendered := "a: 1\nnew: 9\nb: 2\n"
	want := "a: 1\nnew: 9\n\nb: 2\n"

	got := string(yamlx.PreserveBlankLines([]byte(original), []byte(rendered)))
	if got != want {
		t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, want)
	}
}

// TestPreserveBlankLinesPreservesLeadingBlankLines verifies blank lines before
// the first content line are restored.
func TestPreserveBlankLinesPreservesLeadingBlankLines(t *testing.T) {
	t.Parallel()

	original := "\na: 1\n"
	rendered := "a: 1\n"

	got := string(yamlx.PreserveBlankLines([]byte(original), []byte(rendered)))
	if got != original {
		t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, original)
	}
}

// TestPreserveBlankLinesReturnsRenderedWhenOriginalEmpty verifies a missing or
// empty original leaves the rendered output untouched.
func TestPreserveBlankLinesReturnsRenderedWhenOriginalEmpty(t *testing.T) {
	t.Parallel()

	rendered := []byte("a: 1\nb: 2\n")
	got := string(yamlx.PreserveBlankLines(nil, rendered))
	if got != string(rendered) {
		t.Errorf("PreserveBlankLines() = %q, want %q", got, rendered)
	}
}

// TestPreserveBlankLinesNoOpWithoutBlankLines verifies a source with no blank
// lines yields the rendered output unchanged.
func TestPreserveBlankLinesNoOpWithoutBlankLines(t *testing.T) {
	t.Parallel()

	original := []byte("a: 1\nb: 2\n")
	rendered := []byte("a: 1\nb: 2\n")
	got := string(yamlx.PreserveBlankLines(original, rendered))
	if got != string(rendered) {
		t.Errorf("PreserveBlankLines() = %q, want %q", got, rendered)
	}
}

// TestPreserveBlankLinesPreservesBlockScalars verifies blank lines inside YAML
// literal and folded block scalars are not duplicated while blank-line
// separators between keys remain intact.
func TestPreserveBlankLinesPreservesBlockScalars(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		original string
		rendered string
		want     string
	}{
		{
			name:     "strip literal block scalar with internal and trailing separators",
			original: "text:\n  dev: unused\n  prod: |-\n    first\n\n    second\n\nother: 1\n",
			rendered: "text:\n  prod: |-\n    first\n\n    second\nother: 1\n",
			want:     "text:\n  prod: |-\n    first\n\n    second\n\nother: 1\n",
		},
		{
			name:     "keep literal block scalar preserves exact trailing newlines",
			original: "text:\n  prod: |+\n    first\n\n    second\n\n\nother: 1\n",
			rendered: "text:\n  prod: |+\n    first\n\n    second\n\n\nother: 1\n",
			want:     "text:\n  prod: |+\n    first\n\n    second\n\n\nother: 1\n",
		},
		{
			name: "folded block scalar with paragraph break",
			original: "bio:\n  dev: skip\n  prod: >-\n" +
				"    line one\n\n    line two\n\nnext: ok\n",
			rendered: "bio:\n  prod: >-\n    line one\n\n    line two\nnext: ok\n",
			want:     "bio:\n  prod: >-\n    line one\n\n    line two\n\nnext: ok\n",
		},
		{
			name: "keep literal block does not absorb following separator after prune",
			original: "text:\n  prod: |+\n    alpha\n\n    beta\n\n" +
				"  dev: unused\n\n\nnext: ok\n",
			rendered: "text:\n  prod: |+\n    alpha\n\n    beta\n\nnext: ok\n",
			want:     "text:\n  prod: |+\n    alpha\n\n    beta\n\nnext: ok\n",
		},
		{
			name:     "keep folded block does not absorb following separator after prune",
			original: "text:\n  prod: >+\n    alpha\n  dev: unused\n\nnext: ok\n",
			rendered: "text:\n  prod: >+\n    alpha\nnext: ok\n",
			want:     "text:\n  prod: >+\n    alpha\nnext: ok\n",
		},
		{
			name:     "multiline quoted scalar does not absorb a removed line's separator",
			original: "text:\n  dev: 'a\n\n\n    b'\n  prod:  'c\n\n    b'\n",
			rendered: "text:\n  prod: 'c\n\n    b'\n",
			want:     "text:\n  prod: 'c\n\n    b'\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := string(yamlx.PreserveBlankLines([]byte(tt.original), []byte(tt.rendered)))
			if got != tt.want {
				t.Errorf("PreserveBlankLines() =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}
