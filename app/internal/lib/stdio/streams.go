package stdio

import (
	"io"
	"strings"
)

// Streams bundles standard input, standard output, and standard error output.
// Any field may be nil; the zero value represents silent, non-interactive I/O
// once normalized.
type Streams struct {
	// In is the standard input reader.
	In io.Reader
	// Out is the standard output writer.
	Out io.Writer
	// ErrOut is the standard error writer.
	ErrOut io.Writer
}

// Normalized returns a copy of Streams with nil input replaced by an empty reader
// (yielding io.EOF) and nil outputs replaced by io.Discard. It is idempotent and
// preserves every supplied non-nil reader or writer unchanged, including
// concrete file identity.
func (s Streams) Normalized() Streams {
	n := s
	if n.In == nil {
		n.In = strings.NewReader("")
	}
	if n.Out == nil {
		n.Out = io.Discard
	}
	if n.ErrOut == nil {
		n.ErrOut = io.Discard
	}
	return n
}
