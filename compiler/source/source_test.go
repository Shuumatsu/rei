package source

import "testing"

// TestLineText exercises the 1-based line accessor across the cases that the line
// index must get right: LF-separated lines, a CRLF file (the '\r' is dropped), a
// final line with no trailing newline, a file that DOES end in a newline (no
// phantom empty final line is materialized by LineText), an empty file, and
// out-of-range lines (returns "").
func TestLineText(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want string
	}{
		{"first-of-three", "alpha\nbeta\ngamma", 1, "alpha"},
		{"middle-of-three", "alpha\nbeta\ngamma", 2, "beta"},
		{"last-no-trailing-nl", "alpha\nbeta\ngamma", 3, "gamma"},

		// CRLF: the carriage return is stripped from the returned text.
		{"crlf-first", "alpha\r\nbeta\r\n", 1, "alpha"},
		{"crlf-second", "alpha\r\nbeta\r\n", 2, "beta"},

		// A lone CR mid-line (not part of a CRLF) is only stripped when it is the
		// final byte of the line; here it terminates the slice so it is dropped.
		{"bare-cr-trailing", "a\rb\r", 1, "a\rb"},

		// Trailing newline: line 3 is the empty string after the last '\n'.
		{"trailing-nl-empty-last", "alpha\nbeta\n", 3, ""},
		{"trailing-nl-content", "alpha\nbeta\n", 1, "alpha"},

		// Empty file: exactly one (empty) line.
		{"empty-file-line1", "", 1, ""},

		// Single line, no newline at all.
		{"single-line", "only", 1, "only"},

		// Out of range below and above return "".
		{"line-zero", "alpha\nbeta", 0, ""},
		{"line-negative", "alpha\nbeta", -1, ""},
		{"line-past-end", "alpha\nbeta", 99, ""},

		// Multibyte: bytes are preserved verbatim (LineText does not re-encode).
		{"multibyte", "héllo\nwörld", 1, "héllo"},
		{"multibyte-second", "héllo\nwörld", 2, "wörld"},

		// A blank middle line.
		{"blank-middle", "a\n\nc", 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := New("test.rei", tc.src)
			if got := f.LineText(tc.line); got != tc.want {
				t.Errorf("LineText(%d) of %q = %q, want %q", tc.line, tc.src, got, tc.want)
			}
		})
	}
}

// TestLines checks the reported line count: one entry per line start, i.e. one
// plus the number of '\n' bytes.
func TestLines(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"empty", "", 1},
		{"single-no-nl", "abc", 1},
		{"two-no-trailing", "a\nb", 2},
		{"trailing-nl-adds-line", "a\nb\n", 3}, // a third (empty) line start after the last '\n'
		{"crlf", "a\r\nb\r\n", 3},
		{"only-newlines", "\n\n\n", 4},
		{"multibyte-newlines", "héllo\nwörld\n", 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := New("f", tc.src).Lines(); got != tc.want {
				t.Errorf("Lines() of %q = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

// TestLineTextCoversEveryLine walks every reported line of a file and confirms
// LineText returns a non-error (in-range) result for each — the line index and
// the accessor agree on the file's extent.
func TestLineTextCoversEveryLine(t *testing.T) {
	src := "one\ntwo\nthree\n"
	f := New("f", src)
	want := []string{"one", "two", "three", ""}
	if f.Lines() != len(want) {
		t.Fatalf("Lines() = %d, want %d", f.Lines(), len(want))
	}
	for i := 1; i <= f.Lines(); i++ {
		if got := f.LineText(i); got != want[i-1] {
			t.Errorf("LineText(%d) = %q, want %q", i, got, want[i-1])
		}
	}
}

// TestNewPreservesNameAndSrc is a basic constructor sanity check.
func TestNewPreservesNameAndSrc(t *testing.T) {
	f := New("path/to/file.rei", "body")
	if f.Name != "path/to/file.rei" {
		t.Errorf("Name = %q", f.Name)
	}
	if f.Src != "body" {
		t.Errorf("Src = %q", f.Src)
	}
}
