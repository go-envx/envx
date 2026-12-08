package printer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/lib/stdio"
)

// boolPtr returns a pointer to b for setting Options.Color explicitly.
func boolPtr(b bool) *bool {
	return &b
}

// newTestPrinter builds a Printer writing to the provided buffers with color
// forced to the given state, so output is deterministic regardless of terminal.
func newTestPrinter(out, errStream *bytes.Buffer, color bool) *Printer {
	return New(Options{Out: out, Err: errStream, Color: boolPtr(color)})
}

// TestLogBlank verifies a single empty line is written to standard error and
// nothing to standard output.
func TestLogBlank(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, true)
	if err := p.LogBlank(); err != nil {
		t.Fatalf("LogBlank() error = %v", err)
	}

	if got := errStream.String(); got != "\n" {
		t.Errorf("err = %q, want %q", got, "\n")
	}
	if out.Len() != 0 {
		t.Errorf("out = %q, want empty", out.String())
	}
}

// TestLogMessage verifies a plain line is written to standard output, uncolored.
func TestLogMessage(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, true)
	if err := p.LogMessage("done"); err != nil {
		t.Fatalf("LogMessage() error = %v", err)
	}

	if got := out.String(); got != "done\n" {
		t.Errorf("out = %q, want %q", got, "done\n")
	}
	if errStream.Len() != 0 {
		t.Errorf("err = %q, want empty", errStream.String())
	}
}

// TestLogWarning verifies warnings carry the glyph, go to standard error, and
// are colored only when color is enabled.
func TestLogWarning(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, true)
	if err := p.LogWarning("missing key"); err != nil {
		t.Fatalf("LogWarning() error = %v", err)
	}

	got := errStream.String()
	if !strings.Contains(got, warningGlyph+"  "+warningLabel) {
		t.Errorf("warning %q missing glyph and label", got)
	}
	if !strings.Contains(got, "\033[33m") {
		t.Errorf("warning %q missing yellow code", got)
	}
	if out.Len() != 0 {
		t.Errorf("out = %q, want empty", out.String())
	}
}

// TestLogWarningNoColor verifies warnings omit escape codes and the glyph when
// color is off, relying on the label to carry severity.
func TestLogWarningNoColor(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, false)
	if err := p.LogWarning("missing key"); err != nil {
		t.Fatalf("LogWarning() error = %v", err)
	}

	want := warningLabel + " missing key\n"
	if got := errStream.String(); got != want {
		t.Errorf("warning = %q, want %q", got, want)
	}
	if strings.Contains(errStream.String(), warningGlyph) {
		t.Error("no-color warning included the glyph")
	}
}

// TestLogErrorNoColor verifies errors omit escape codes and the glyph when color
// is off, relying on the label to carry severity.
func TestLogErrorNoColor(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, false)
	if err := p.LogError("3 value(s) failed"); err != nil {
		t.Fatalf("LogError() error = %v", err)
	}

	want := errorLabel + " 3 value(s) failed\n"
	if got := errStream.String(); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if strings.Contains(errStream.String(), errorGlyph) {
		t.Error("no-color error included the glyph")
	}
}

// TestLogError verifies errors carry the glyph, go to standard error, and are
// red (not bold) when color is enabled, so the hue matches error-severity table
// cells.
func TestLogError(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := newTestPrinter(&out, &errStream, true)
	if err := p.LogError("3 value(s) failed"); err != nil {
		t.Fatalf("LogError() error = %v", err)
	}

	got := errStream.String()
	if !strings.Contains(got, errorGlyph+"  "+errorLabel) {
		t.Errorf("error %q missing glyph and label", got)
	}
	if !strings.Contains(got, "\033[31m") {
		t.Errorf("error %q missing red code", got)
	}
	if strings.Contains(got, "\033[1m") {
		t.Errorf("error %q should not be bold", got)
	}
	if out.Len() != 0 {
		t.Errorf("out = %q, want empty", out.String())
	}
}

// TestNewAutoDetectsNonTerminal verifies a non-terminal writer with no override
// disables color.
func TestNewAutoDetectsNonTerminal(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := New(Options{Out: &out, Err: &errStream})
	if p.outStyle.Enabled() {
		t.Error("outStyle enabled for a non-terminal writer")
	}
	if p.errStyle.Enabled() {
		t.Error("errStyle enabled for a non-terminal writer")
	}
}

// TestColorEnabledNoColor verifies NO_COLOR is honored when non-empty, and ignored
// when empty.
func TestColorEnabledNoColor(t *testing.T) {
	var buf bytes.Buffer

	// Explicit override always wins over environment.
	enabled := true
	t.Setenv("NO_COLOR", "1")
	if !colorEnabled(&buf, &enabled) {
		t.Error("colorEnabled with explicit true should be enabled despite NO_COLOR=1")
	}

	// Non-terminal writer should still disable color even when NO_COLOR is empty.
	t.Setenv("NO_COLOR", "")
	if colorEnabled(&buf, nil) {
		t.Error("colorEnabled with non-terminal buffer should be false when NO_COLOR=\"\"")
	}
}

// TestNewPlain verifies styling is disabled.
func TestNewPlain(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	p := NewPlain(&out, &errStream)
	if p.outStyle.Enabled() {
		t.Error("outStyle enabled for NewPlain")
	}
	if p.errStyle.Enabled() {
		t.Error("errStyle enabled for NewPlain")
	}
}

// TestNewDiscard verifies output is discarded.
func TestNewDiscard(t *testing.T) {
	t.Parallel()

	p := NewDiscard()
	if err := p.LogMessage("hello"); err != nil {
		t.Fatalf("LogMessage() error = %v", err)
	}
	if err := p.LogError("boom"); err != nil {
		t.Fatalf("LogError() error = %v", err)
	}
}

// TestNewStreams verifies streams bundle initialization.
func TestNewStreams(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	s := stdio.Streams{Out: &out, ErrOut: &errStream}
	p := NewStreams(s)

	if err := p.LogMessage("from streams"); err != nil {
		t.Fatalf("LogMessage() error = %v", err)
	}
	if got := out.String(); got != "from streams\n" {
		t.Errorf("out = %q, want %q", got, "from streams\n")
	}

	if err := p.LogError("err from streams"); err != nil {
		t.Fatalf("LogError() error = %v", err)
	}
	if !strings.Contains(errStream.String(), "err from streams") {
		t.Errorf("err = %q, want containing error", errStream.String())
	}
}

// TestNewStreamsNilNormalized verifies nil streams normalize to io.Discard.
func TestNewStreamsNilNormalized(t *testing.T) {
	t.Parallel()

	p := NewStreams(stdio.Streams{})
	if err := p.LogMessage("discarded"); err != nil {
		t.Fatalf("LogMessage() on nil streams error = %v", err)
	}
	if err := p.LogError("discarded"); err != nil {
		t.Fatalf("LogError() on nil streams error = %v", err)
	}
}

// TestNewPlainStreams verifies stream bundle initialization with styling off.
func TestNewPlainStreams(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	s := stdio.Streams{Out: &out, ErrOut: &errStream}
	p := NewPlainStreams(s)

	if p.outStyle.Enabled() {
		t.Error("outStyle enabled for NewPlainStreams")
	}
	if p.errStyle.Enabled() {
		t.Error("errStyle enabled for NewPlainStreams")
	}

	if err := p.LogWarning("warn"); err != nil {
		t.Fatalf("LogWarning() error = %v", err)
	}
	if strings.Contains(errStream.String(), "\033") {
		t.Error("LogWarning() contained escape code")
	}
}

// TestOptionsWithStreams verifies Options with Streams field.
func TestOptionsWithStreams(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	s := stdio.Streams{Out: &out, ErrOut: &errStream}
	p := New(Options{Streams: s})

	if err := p.LogMessage("hello options streams"); err != nil {
		t.Fatalf("LogMessage() error = %v", err)
	}
	if got := out.String(); got != "hello options streams\n" {
		t.Errorf("out = %q, want %q", got, "hello options streams\n")
	}
}

// TestPrinterAccessors verifies Out, Err, and Streams accessors.
func TestPrinterAccessors(t *testing.T) {
	t.Parallel()

	var out, errStream bytes.Buffer
	s := stdio.Streams{Out: &out, ErrOut: &errStream}
	p := NewStreams(s)

	if p.Out() != &out {
		t.Errorf("p.Out() = %v, want %v", p.Out(), &out)
	}
	if p.Err() != &errStream {
		t.Errorf("p.Err() = %v, want %v", p.Err(), &errStream)
	}

	streams := p.Streams()
	if streams.Out != &out || streams.ErrOut != &errStream {
		t.Errorf("p.Streams() = %+v, want out and errStream", streams)
	}
	if p.OutStyle().Enabled() {
		t.Error("OutStyle().Enabled() = true for non-terminal buffer, want false")
	}

	plain := NewPlain(&out, &errStream)
	if plain.OutStyle().Enabled() {
		t.Error("OutStyle().Enabled() = true for NewPlain, want false")
	}

	styled := newTestPrinter(&out, &errStream, true)
	if !styled.OutStyle().Enabled() {
		t.Error("OutStyle().Enabled() = false for color-enabled printer, want true")
	}
}
