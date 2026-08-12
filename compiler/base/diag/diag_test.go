package diag

import (
	"strings"
	"testing"

	"rei.dev/compiler/base/source"
	"rei.dev/compiler/base/token"
)

func TestRenderCaret(t *testing.T) {
	f := source.New("ex.rei", "let x = 1\nlet y = $\n")
	d := Diagnostic{
		Pos:      token.Pos{Offset: 18, Line: 2, Col: 9},
		End:      token.Pos{Offset: 19, Line: 2, Col: 10},
		Severity: Error,
		Msg:      "unexpected character '$'",
		Notes:    []string{"only the operators in §6 are valid here"},
	}
	got := Render(f, d)
	for _, want := range []string{
		"ex.rei:2:9: error: unexpected character '$'",
		"  2 | let y = $",
		"  = note: only the operators in §6 are valid here",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render missing %q in:\n%s", want, got)
		}
	}

	// The caret must sit directly under the '$' on the source line.
	lines := strings.Split(got, "\n")
	var srcLine, caretLine string
	for _, ln := range lines {
		switch {
		case strings.Contains(ln, "let y = $"):
			srcLine = ln
		case strings.Contains(ln, "^"):
			caretLine = ln
		}
	}
	if strings.IndexByte(caretLine, '^') != strings.IndexByte(srcLine, '$') {
		t.Errorf("caret not aligned under '$':\n%s", got)
	}
}

// caretCol reports the display column of the first '^' in the caret line, and
// targetCol reports the display column of byte target on the source line, both
// measured the way a terminal renders the gutter prefix: a tab advances to the
// next multiple-of-8 stop, every other rune is one cell. The caret must line up
// with the target under that model, regardless of tabs or multibyte runes.
func displayColOfByte(s string, byteIdx int) int {
	col := 0
	for i, r := range s {
		if i >= byteIdx {
			break
		}
		if r == '\t' {
			col += 8 - col%8
		} else {
			col++
		}
	}
	return col
}

// TestRenderCaretTab checks a tab-indented line: after the leading tab the
// caret must sit under the target, with the tab preserved (not flattened to a
// single space) so the terminal's tab stop lines both up.
func TestRenderCaretTab(t *testing.T) {
	// "fn main() {\n\tlet x = $\n}\n" — the '$' is on line 2, after a tab.
	f := source.New("ex.rei", "fn main() {\n\tlet x = $\n}\n")
	d := Diagnostic{
		Pos:      token.Pos{Offset: 21, Line: 2, Col: 10},
		End:      token.Pos{Offset: 22, Line: 2, Col: 11},
		Severity: Error,
		Msg:      "unexpected character '$'",
	}
	got := Render(f, d)

	srcLine, caretLine := pickLines(got, "let x = $")
	// The caret prefix must keep the leading tab as a tab.
	if !strings.HasPrefix(caretLine[strings.Index(caretLine, "| ")+2:], "\t") {
		t.Errorf("caret prefix did not preserve the leading tab:\n%q", caretLine)
	}
	// And after expansion the caret must align under the '$'.
	srcBody := srcLine[strings.Index(srcLine, "| ")+2:]
	caretBody := caretLine[strings.Index(caretLine, "| ")+2:]
	wantCol := displayColOfByte(srcBody, strings.IndexByte(srcBody, '$'))
	gotCol := displayColOfByte(caretBody, strings.IndexByte(caretBody, '^'))
	if gotCol != wantCol {
		t.Errorf("caret display column %d != target %d (tab expansion):\n%s", gotCol, wantCol, got)
	}
}

// TestRenderCaretMultibyte checks a line with a multibyte rune before the span:
// the byte-based Col would over-count, so the caret must still land under the
// target by display cells, not bytes.
func TestRenderCaretMultibyte(t *testing.T) {
	// "let café = $\n" — 'é' is two bytes, so byte Col 13 for '$' is one byte
	// past the rune count; the caret must still sit under '$'.
	f := source.New("ex.rei", "let café = $\n")
	d := Diagnostic{
		Pos:      token.Pos{Offset: 12, Line: 1, Col: 13},
		End:      token.Pos{Offset: 13, Line: 1, Col: 14},
		Severity: Error,
		Msg:      "unexpected character '$'",
	}
	got := Render(f, d)

	srcLine, caretLine := pickLines(got, "let café = $")
	srcBody := srcLine[strings.Index(srcLine, "| ")+2:]
	caretBody := caretLine[strings.Index(caretLine, "| ")+2:]
	wantCol := displayColOfByte(srcBody, strings.IndexByte(srcBody, '$'))
	gotCol := displayColOfByte(caretBody, strings.IndexByte(caretBody, '^'))
	if gotCol != wantCol {
		t.Errorf("caret display column %d != target %d (multibyte prefix):\n%s", gotCol, wantCol, got)
	}
}

// TestRenderCaretMultibyteSpanWidth checks that a span covering a multibyte
// identifier is measured in runes, not bytes (so "café" underlines with 4
// carets, not 5).
func TestRenderCaretMultibyteSpanWidth(t *testing.T) {
	f := source.New("ex.rei", "let café = 1\n")
	d := Diagnostic{
		Pos:      token.Pos{Offset: 4, Line: 1, Col: 5},  // start of café
		End:      token.Pos{Offset: 9, Line: 1, Col: 10}, // one past café
		Severity: Error,
		Msg:      "unused binding",
	}
	got := Render(f, d)
	_, caretLine := pickLines(got, "let café = 1")
	if n := strings.Count(caretLine, "^"); n != 4 {
		t.Errorf("span width = %d carets, want 4 (runes, not bytes):\n%s", n, got)
	}
}

// TestRenderCaretMultiLine checks that a span crossing lines underlines to the
// end of the first line (rustc-style) instead of drawing a single mismatched
// caret.
func TestRenderCaretMultiLine(t *testing.T) {
	// span: foo( ... baz) across lines 1..3.
	f := source.New("ex.rei", "let x = foo(\n  bar,\n  baz)\n")
	d := Diagnostic{
		Pos:      token.Pos{Offset: 8, Line: 1, Col: 9},  // start of foo
		End:      token.Pos{Offset: 26, Line: 3, Col: 7}, // one past baz)
		Severity: Error,
		Msg:      "call spans multiple lines",
	}
	got := Render(f, d)
	srcLine, caretLine := pickLines(got, "let x = foo(")
	caretBody := caretLine[strings.Index(caretLine, "| ")+2:]
	// "foo(" runs to the end of line 1 → 4 carets.
	if n := strings.Count(caretLine, "^"); n != 4 {
		t.Errorf("multi-line span underlined %d cells, want 4 (to end of line 1):\n%s", n, got)
	}
	// The first caret must align under 'f' of foo.
	srcBody := srcLine[strings.Index(srcLine, "| ")+2:]
	wantCol := displayColOfByte(srcBody, strings.Index(srcBody, "foo"))
	gotCol := displayColOfByte(caretBody, strings.IndexByte(caretBody, '^'))
	if gotCol != wantCol {
		t.Errorf("multi-line caret start col %d != target %d:\n%s", gotCol, wantCol, got)
	}
}

// pickLines extracts the gutter source line containing marker and the caret
// line that follows it from a rendered diagnostic.
func pickLines(rendered, marker string) (srcLine, caretLine string) {
	lines := strings.Split(rendered, "\n")
	for i, ln := range lines {
		if strings.Contains(ln, marker) {
			srcLine = ln
			if i+1 < len(lines) {
				caretLine = lines[i+1]
			}
			return srcLine, caretLine
		}
	}
	return "", ""
}

func TestBagErrorsAndSort(t *testing.T) {
	f := source.New("ex.rei", "abc\n")
	var b Bag
	b.Errorf(token.Pos{Offset: 2, Line: 1, Col: 3}, "second")
	b.Errorf(token.Pos{Offset: 0, Line: 1, Col: 1}, "first")
	if !b.HasErrors() || b.Count() != 2 {
		t.Fatalf("expected 2 errors, got %d (hasErrors=%v)", b.Count(), b.HasErrors())
	}
	out := RenderAll(f, &b)
	if strings.Index(out, "first") > strings.Index(out, "second") {
		t.Errorf("diagnostics not sorted by position:\n%s", out)
	}
}
