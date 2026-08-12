package typecheck

import (
	"strings"
	"testing"

	"rei.dev/compiler/syntax/parser"
)

// TestSliceRangeOK checks that range slicing a Slice (half-open, inclusive, and
// the open-ended forms) type-checks and yields a Slice.
func TestSliceRangeOK(t *testing.T) {
	src := "fn f(xs: Slice<Int>) -> Int {\n" +
		"  let a = xs[1..3];\n" +
		"  let b = xs[0..=2];\n" +
		"  let c = xs[2..];\n" +
		"  let d = xs[..2];\n" +
		"  let e = xs[..];\n" +
		"  slice::len(a) + slice::len(b) + slice::len(c) + slice::len(d) + slice::len(e)\n" +
		"}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("valid range slicing should type-check, got: %q", got)
	}
}

// TestSliceRangeNonSlice checks that range-slicing a non-Slice is rejected.
func TestSliceRangeNonSlice(t *testing.T) {
	if got := checkSrc(t, "fn f(n: Int) -> Int { n[0..1] }"); !strings.Contains(got, "range-slice") {
		t.Errorf("range-slicing an Int should error, got: %q", got)
	}
}

// TestSliceRangeBoundMustBeInt checks that a non-Int bound is rejected.
func TestSliceRangeBoundMustBeInt(t *testing.T) {
	if got := checkSrc(t, "fn f(xs: Slice<Int>) -> Int { slice::len(xs[true..2]) }"); got == "" {
		t.Errorf("a non-Int range bound should error")
	}
}

// TestSliceRangeNotAssignable checks that a range slice is not an assignable place
// (rejected at parse time as a non-lvalue chain).
func TestSliceRangeNotAssignable(t *testing.T) {
	src := "fn f() -> Unit { let mut xs = [1, 2, 3];\n  xs[0..2] = [9, 9] }"
	_, pbag := parser.Parse(src)
	var msgs []string
	for _, d := range pbag.All() {
		msgs = append(msgs, d.Msg)
	}
	if joined := strings.Join(msgs, "\n"); !strings.Contains(joined, "assignable place") {
		t.Errorf("assigning to a range slice should be rejected, got: %q", joined)
	}
}

// TestSliceMutViewNeedsMutablePlace checks that `&mut s[a..b]` requires a mutable
// receiver, while indexing through it auto-derefs.
func TestSliceMutViewNeedsMutablePlace(t *testing.T) {
	mut := "fn f() -> Int { let mut xs = [1, 2, 3];\n  let v = &mut xs[0..2];\n  v[0] }"
	if got := checkSrc(t, mut); got != "" {
		t.Errorf("`&mut` of a mutable slice place should type-check, got: %q", got)
	}
	imm := "fn f(xs: Slice<Int>) -> Int { let v = &mut xs[0..2];\n  v[0] }"
	if got := checkSrc(t, imm); !strings.Contains(got, "mutable place") {
		t.Errorf("`&mut` of an immutable slice should error, got: %q", got)
	}
}
