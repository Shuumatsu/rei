package parser

import (
	"strings"
	"testing"

	"rei/internal/ast"
)

// TestFormatComments checks that `rei fmt` preserves comments (leading, in-body,
// and trailing) and uses 4-space indentation, and that the result is idempotent.
func TestFormatComments(t *testing.T) {
	src := "// header doc\n" +
		"type T = A | B\n\n" +
		"fn f() -> Int {\n" +
		"  // a leading body comment\n" +
		"  let x = 1 // trailing on let\n" +
		"  match x {\n" +
		"    0 -> 0 // zero\n" +
		"    _ -> x\n" +
		"  }\n" +
		"}\n"
	mod, comments, bag := ParseWithComments(src)
	if bag.HasErrors() {
		t.Fatalf("seed did not parse:\n%v", bag.All())
	}
	out := ast.FormatWithComments(mod, comments)
	for _, want := range []string{"// header doc", "// a leading body comment", "// trailing on let", "// zero"} {
		if !strings.Contains(out, want) {
			t.Errorf("comment %q was dropped:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "\n    let x = 1") {
		t.Errorf("expected 4-space indentation:\n%s", out)
	}
	// Idempotence: formatting the output again yields the same text.
	mod2, comments2, bag2 := ParseWithComments(out)
	if bag2.HasErrors() {
		t.Fatalf("formatted output did not re-parse:\n%s\n%v", out, bag2.All())
	}
	if out2 := ast.FormatWithComments(mod2, comments2); out2 != out {
		t.Errorf("format is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out, out2)
	}
}

// TestFormatRoundtrip checks that formatting is idempotent and that formatted
// output re-parses without error (so `rei fmt` is a faithful transformation).
func TestFormatRoundtrip(t *testing.T) {
	srcs := []string{
		"fn add(a: Int, b: Int) -> Int { a + b * 2 - 1 }",
		"type Shape = Circle(radius: Float) | Rect(w: Float, h: Float)\npub fn area(s: Shape) -> Float {\n  match s {\n    .Circle(r) -> 3.14159 * r * r\n    .Rect(w, h) -> w * h\n  }\n}",
		"fn f(xs: List<Int>) -> Int { xs |> list.map(|n| n * 2) |> list.len }",
		"fn g(o: Option<Int>) -> Int { if let Some(x) = o { x } else { 0 } }",
		"type Point = { x: Int, y: Int } derive(Eq, Show)",
		"fn h() -> Int { let mut a = 1\n a += 2\n a }",
		"fn keys(m: Map<k, v>) -> Int where k: Comparable { 0 }",
	}
	for _, src := range srcs {
		mod, bag := Parse(src)
		if bag.HasErrors() {
			t.Fatalf("seed did not parse: %q\n%v", src, bag.All())
		}
		out1 := ast.Format(mod)

		mod2, bag2 := Parse(out1)
		if bag2.HasErrors() {
			t.Errorf("formatted output did not re-parse:\n%s\nerrors: %v", out1, bag2.All())
			continue
		}
		out2 := ast.Format(mod2)
		if out1 != out2 {
			t.Errorf("format is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out1, out2)
		}
	}
}
