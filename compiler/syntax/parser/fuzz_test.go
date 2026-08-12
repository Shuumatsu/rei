package parser

import (
	"testing"

	"rei.dev/compiler/syntax/ast"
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
