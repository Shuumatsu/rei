package diag

import (
	"strings"
	"testing"

	"rei.dev/shared/source"
	"rei.dev/shared/token"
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
