package parser

import (
	"testing"

	"rei.dev/syntax/ast"
)

// FuzzParse asserts the parser never panics and always terminates on arbitrary
// input (well-formed or not).
func FuzzParse(f *testing.F) {
	seeds := []string{
		"fn f(x: Int) -> Int { x + 1 }",
		"type Shape = Circle(Float) | Rect(Float, Float)",
		"fn f() -> Int { match x { Some(y) -> y, None -> 0 } }",
		"fn f() -> Int { a |> g |> h }",
		"fn f() -> Int { g(|x| a + b, c) }",
		"fn f(m: Map<k, List<v>>) -> Int { 0 }",
		"impl Point { fn show(&self) -> String { self.name } }",
		"interface ReadWriter: Reader + Writer { fn flush(&mut self) -> Unit }",
		"",
		"fn",
		"}{)(",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		mod, _ := Parse(src) // must not panic; errors are fine
		if mod == nil {
			t.Fatal("Parse returned a nil module")
		}
		_ = ast.Print(mod)
	})
}

// FuzzFormatComments asserts the comment-aware formatter never panics and, for
// inputs that parse cleanly, never drops a comment or produces output that fails
// to re-parse. This guards the multi-line comment-anchoring path added for the
// syntax-review #6 fix (comments inside expressions / single-line constructs).
func FuzzFormatComments(f *testing.F) {
	seeds := []string{
		"fn f() -> Int { let p = Point { x: 1, // x\ny: 2 }\n0 }",
		"type T = A // a\n| B(Int) // b\n| C",
		"type R = { x: Int, // fx\ny: Int } derive(Eq)",
		"fn g() -> Int { foo(1, // one\n2, 3) }",
		"fn h() -> Int { let xs = [1, 2, // two\n3] 0 }",
		"fn k(p: P) -> P { { ..p, x: 1 // upd\n} }",
		"fn m(n: Int) -> Int { let y = match n { 0 -> 0 // z\n_ -> 1 } y }",
		"fn n() -> Int { let z = { let a = 1 // a\na } z }",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		mod, comments, bag := ParseWithComments(src)
		if mod == nil {
			t.Fatal("ParseWithComments returned a nil module")
		}
		out := ast.FormatWithComments(mod, comments) // must not panic
		if bag.HasErrors() {
			return // only clean inputs carry the no-drop / re-parse guarantee
		}
		_, comments2, bag2 := ParseWithComments(out)
		if bag2.HasErrors() {
			t.Fatalf("formatted clean input did not re-parse:\nsrc=%q\nout=\n%s\nerrs=%v",
				src, out, bag2.All())
		}
		if len(comments2) != len(comments) {
			t.Fatalf("comment count changed: %d -> %d\nsrc=%q\nout=\n%s",
				len(comments), len(comments2), src, out)
		}
	})
}
