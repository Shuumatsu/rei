package typecheck

import (
	"testing"

	"rei.dev/compiler/syntax/parser"
)

// FuzzCheck asserts the type checker never panics on parseable input. Inputs
// with `import` are skipped so the fuzzer does not shell out to the Go toolchain.
func FuzzCheck(f *testing.F) {
	seeds := []string{
		"fn f() -> Int { 1 + 2 }",
		"type S = A(Int) | B\nfn f(s: S) -> Int { match s { .A(x) -> x, .B -> 0 } }",
		"fn id(x: a) -> a { x }\nfn f() -> Int { id(5) }",
		"fn f(o: Option<Int>) -> Int { match o { Some(x) -> x, None -> 0 } }",
		"fn f() -> Int { let mut x = 0;\n x += 1;\n x }",
		"fn f() -> Int { [1,2,3] |> slice::len }",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		mod, pbag := parser.Parse(src)
		if pbag.HasErrors() || mod == nil {
			return
		}
		for _, im := range mod.Imports {
			_ = im
			return // skip programs with imports (would invoke go/packages)
		}
		_, _ = Check(mod) // must not panic
	})
}
