package typecheck

import (
	"testing"

	"rei.dev/compiler/ffi"
	"rei.dev/compiler/syntax/parser"
)

// TestSharedLoaderCachesAcrossModules proves REVIEW.md M4 end-to-end through typecheck:
// when a *ffi.Loader is threaded via LoadConfig, two modules importing the same Go
// package share one loaded *ffi.Package (the loader's cache) instead of each
// running packages.Load. The identical pointer in both modules' FFI maps is the
// observable proof.
func TestSharedLoaderCachesAcrossModules(t *testing.T) {
	loader := ffi.NewLoader()
	src := "import \"fmt\"\nfn use_it() -> Unit { let _ = fmt::println(\"hi\"); }\n"

	load := func() *ffi.Package {
		mod, pbag := parser.Parse(src)
		if pbag.HasErrors() {
			t.Fatalf("parse errors: %v", pbag.All())
		}
		info, _, bag := CheckModuleConfig(mod, nil, LoadConfig{Dir: ".", Loader: loader})
		if bag.HasErrors() {
			t.Fatalf("check errors: %v", bag.All())
		}
		pkg := info.FFI["fmt"]
		if pkg == nil {
			t.Fatal("fmt package was not surfaced")
		}
		return pkg
	}

	first := load()
	second := load()
	if first != second {
		t.Fatalf("shared loader did not cache fmt across modules: %p vs %p", first, second)
	}
}

// TestNoLoaderStillWorks checks the uncached path (Loader nil): a module importing
// a Go package still checks successfully, just without the cross-module cache.
func TestNoLoaderStillWorks(t *testing.T) {
	mod, pbag := parser.Parse("import \"fmt\"\nfn use_it() -> Unit { let _ = fmt::println(\"hi\"); }\n")
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	info, _, bag := CheckModuleConfig(mod, nil, LoadConfig{Dir: "."})
	if bag.HasErrors() {
		t.Fatalf("check errors: %v", bag.All())
	}
	if info.FFI["fmt"] == nil {
		t.Fatal("fmt package was not surfaced without a loader")
	}
}
