package hostenv_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

// writeNamed writes content to name inside a temporary directory and returns
// its path.
func writeNamed(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestFromParsesEnviron verifies From parses KEY=value entries, preserves empty
// values and embedded equals signs, ignores malformed entries, and keeps the
// last duplicate key.
func TestFromParsesEnviron(t *testing.T) {
	t.Parallel()

	l := hostenv.From([]string{"A=1", "EMPTY=", "URL=x?a=b", "NOEQ", "A=2"})
	cases := map[string]string{"A": "2", "EMPTY": "", "URL": "x?a=b"}
	for name, want := range cases {
		v, ok, err := l.Get(name)
		if err != nil || !ok || v.Value != want || v.File != "" {
			t.Errorf("Get(%q) = (%+v, %v, %v), want value %q", name, v, ok, err, want)
		}
	}
	if _, ok, _ := l.Get("NOEQ"); ok {
		t.Error("entry without '=' should be ignored")
	}
}

// TestNilLookupIsEmpty verifies a nil Lookup returns empty results without
// error.
func TestNilLookupIsEmpty(t *testing.T) {
	t.Parallel()

	var l *hostenv.Lookup
	if _, ok, err := l.Get("X"); ok || err != nil {
		t.Errorf("Get = (%v, %v), want absent", ok, err)
	}
	all, err := l.All()
	if err != nil || all == nil || len(all) != 0 {
		t.Errorf("All = (%v, %v), want empty non-nil map", all, err)
	}
	if file, err := l.File(); file != "" || err != nil {
		t.Errorf("File = (%q, %v), want empty", file, err)
	}
}

// TestDefaultEnvironUsesProcess verifies NewLookup falls back to os.Environ
// when Options.Environ is nil.
func TestDefaultEnvironUsesProcess(t *testing.T) {
	t.Setenv("LIB_HOSTENV_PRESENT", "yes")

	v, ok, err := hostenv.NewLookup(hostenv.Options{}).Get("LIB_HOSTENV_PRESENT")
	if err != nil || !ok || v.Value != "yes" {
		t.Errorf("Get = (%+v, %v, %v)", v, ok, err)
	}
}

// TestAllReturnsCopy verifies mutating the map returned by All does not affect
// cached variables.
func TestAllReturnsCopy(t *testing.T) {
	t.Parallel()

	l := hostenv.From([]string{"A=1"})
	all, _ := l.All()
	all["A"] = hostenv.Var{Value: "changed"}
	delete(all, "A")
	if v, ok, _ := l.Get("A"); !ok || v.Value != "1" {
		t.Errorf("lookup was mutated: (%+v, %v)", v, ok)
	}
}

// TestValuesReturnsValuesByName verifies Values extracts raw string values and
// handles a nil Lookup.
func TestValuesReturnsValuesByName(t *testing.T) {
	t.Parallel()

	got, err := hostenv.From([]string{"A=1", "EMPTY="}).Values()
	if err != nil || len(got) != 2 || got["A"] != "1" || got["EMPTY"] != "" {
		t.Errorf("Values() = %v, %v", got, err)
	}
	var nilLookup *hostenv.Lookup
	if got, err := nilLookup.Values(); err != nil || len(got) != 0 {
		t.Errorf("nil Values() = %v, %v", got, err)
	}
}

// TestPrecedence verifies process environment variables override dotenv file
// values, including when the process value is empty.
func TestPrecedence(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"envx.local.env", ".env"} {
		content := "BOTH=file\nONLY_FILE=f\nEMPTY_WINS=file\n"
		file := writeNamed(t, name, content)
		l := hostenv.NewLookup(hostenv.Options{
			File:    file,
			Environ: func() []string { return []string{"BOTH=proc", "EMPTY_WINS="} },
		})

		tests := []struct {
			name, value, file string
		}{
			{"BOTH", "proc", ""},
			{"ONLY_FILE", "f", file},
			{"EMPTY_WINS", "", ""},
		}
		for _, tc := range tests {
			v, ok, err := l.Get(tc.name)
			if err != nil || !ok || v.Value != tc.value || v.File != tc.file {
				t.Errorf(
					"%s: Get(%q) = (%+v, %v, %v), want (%q, %q)",
					name, tc.name, v, ok, err, tc.value, tc.file,
				)
			}
		}
	}
}

// TestMissingFileIsEmpty verifies a nonexistent dotenv file is treated as empty
// without error.
func TestMissingFileIsEmpty(t *testing.T) {
	t.Parallel()

	l := hostenv.NewLookup(hostenv.Options{
		File:    filepath.Join(t.TempDir(), "absent.env"),
		Environ: func() []string { return []string{"A=1"} },
	})
	all, err := l.All()
	if err != nil || len(all) != 1 {
		t.Errorf("All = (%v, %v), want one variable", all, err)
	}
}

// TestUnreadableFileErrors verifies an unreadable file path returns an error
// naming the path.
func TestUnreadableFileErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	l := hostenv.NewLookup(hostenv.Options{
		File:    dir,
		Environ: func() []string { return nil },
	})
	_, err := l.All()
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("err = %v, want one naming %s", err, dir)
	}
}

// TestParseDotenv verifies dotenv comments, quoting, exports, empty values, and
// duplicate keys are parsed accurately.
func TestParseDotenv(t *testing.T) {
	t.Parallel()

	content := strings.Join([]string{
		"# comment",
		"",
		"PLAIN=value",
		"export EXPORTED=yes",
		"SINGLE='lit $$X # kept'",
		`DOUBLE="a\nb"`,
		"EMPTY=",
		"EQ=a=b",
		"DUP=first",
		"DUP=last",
	}, "\n")
	l := hostenv.NewLookup(hostenv.Options{
		File:    writeNamed(t, ".env", content),
		Environ: func() []string { return nil },
	})
	want := map[string]string{
		"PLAIN":    "value",
		"EXPORTED": "yes",
		"SINGLE":   "lit $$X # kept",
		"DOUBLE":   "a\nb",
		"EMPTY":    "",
		"EQ":       "a=b",
		"DUP":      "last",
	}
	all, err := l.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != len(want) {
		t.Errorf("got %d variables, want %d: %v", len(all), len(want), all)
	}
	for name, value := range want {
		if got := all[name].Value; got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

// TestMalformedFileNamesFile verifies syntax errors include the dotenv file
// path.
func TestMalformedFileNamesFile(t *testing.T) {
	t.Parallel()

	file := writeNamed(t, ".env", "A=\"unterminated\n")
	_, err := hostenv.NewLookup(hostenv.Options{File: file}).All()
	if err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("err = %v, want one naming the file", err)
	}
}

// TestFileVarOverridesFile verifies Options.FileVar replaces Options.File when
// set to a non-empty process variable.
func TestFileVarOverridesFile(t *testing.T) {
	t.Parallel()

	defaultFile := writeNamed(t, "envx.local.env", "FROM=default\n")
	override := writeNamed(t, "machine.env", "FROM=override\nONLY=o\n")

	tests := []struct {
		name    string
		environ []string
		want    string
		wantSrc string
	}{
		{"no override", nil, "default", defaultFile},
		{"empty is unset", []string{"LOCAL_ENV_PATH="}, "default", defaultFile},
		{"override", []string{"LOCAL_ENV_PATH=" + override}, "override", override},
		{
			"missing override is empty",
			[]string{"LOCAL_ENV_PATH=" + filepath.Join(t.TempDir(), "none.env")},
			"", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := hostenv.NewLookup(hostenv.Options{
				File:    defaultFile,
				FileVar: "LOCAL_ENV_PATH",
				Environ: func() []string { return tt.environ },
			})
			v, ok, err := l.Get("FROM")
			if err != nil || ok != (tt.want != "") || v.Value != tt.want ||
				v.File != tt.wantSrc {
				t.Errorf("Get(FROM) = (%+v, %v, %v), want %q from %q",
					v, ok, err, tt.want, tt.wantSrc)
			}
		})
	}
}

// TestReadsOnceAndMemoizesErrors verifies the environment is read once and load
// errors are memoized across calls.
func TestReadsOnceAndMemoizesErrors(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	l := hostenv.NewLookup(hostenv.Options{Environ: func() []string {
		calls.Add(1)
		return []string{"A=1"}
	}})
	for range 3 {
		if _, _, err := l.Get("A"); err != nil {
			t.Fatal(err)
		}
		if _, err := l.All(); err != nil {
			t.Fatal(err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("environment read %d times, want 1", got)
	}

	bad := hostenv.NewLookup(hostenv.Options{
		File: writeNamed(t, "envx.local.env", "BROKEN=\"x\n"),
	})
	_, _, first := bad.Get("A")
	_, second := bad.All()
	if first == nil || second == nil || first.Error() != second.Error() {
		t.Errorf("errors = %v, %v, want the same memoized error", first, second)
	}
}

// TestConcurrentFirstReads verifies concurrent initial reads invoke the
// environment loader only once.
func TestConcurrentFirstReads(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	l := hostenv.NewLookup(hostenv.Options{Environ: func() []string {
		calls.Add(1)
		return []string{"A=1"}
	}})
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if v, ok, err := l.Get("A"); err != nil || !ok || v.Value != "1" {
				t.Errorf("Get = (%+v, %v, %v)", v, ok, err)
			}
		})
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Errorf("environment read %d times, want 1", got)
	}
}
