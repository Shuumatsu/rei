package parser

import (
	"testing"

	"rei/internal/ast"
)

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
