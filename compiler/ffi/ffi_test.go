package ffi

import (
	gotypes "go/types"
	"strings"
	"testing"

	"rei.dev/compiler/typing/types"
)

// TestVariadicFmtSurfaces proves REVIEW.md #18: a variadic Go function is no
// longer silently dropped. Importing "fmt" surfaces its variadic functions
// (Printf/Println/Sprintf/Errorf, …), each marked Variadic with its trailing
// `...U` surfaced as the ELEMENT type U (not a Slice<U>) — variadics are a
// call-site feature. fmt's `...any` element is Dynamic, into which any value
// coerces (DYNAMICS §6).
func TestVariadicFmtSurfaces(t *testing.T) {
	pkg, err := Load("fmt", ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"println", "printf", "sprintf", "errorf"} {
		sig := pkg.Funcs[name]
		if sig == nil {
			t.Fatalf("fmt.%s was dropped (variadic function not surfaced)", name)
		}
		if sig.Opaque != "" {
			t.Fatalf("fmt.%s surfaced opaque (%s), want a real signature", name, sig.Opaque)
		}
		if !sig.Variadic {
			t.Fatalf("fmt.%s not marked Variadic", name)
		}
		if len(sig.Params) == 0 {
			t.Fatalf("fmt.%s has no parameters", name)
		}
		// The trailing param is the element type U directly (Dynamic for `...any`),
		// NOT wrapped in a Slice.
		last := sig.Params[len(sig.Params)-1]
		con, ok := last.(*types.Con)
		if !ok || con.Name != "Dynamic" {
			t.Fatalf("fmt.%s trailing variadic element = %v, want Dynamic (not Slice<U>)", name, last)
		}
	}
}

// TestVariadicElementType checks the trailing `...U` surfaces as the element's own
// rei type U directly (here `...string` → String), with Variadic set — not wrapped
// in a Slice, since variadics are checked/emitted at the call site.
func TestVariadicElementType(t *testing.T) {
	pkg, err := Load("path", ".") // path.Join(elem ...string) string
	if err != nil {
		t.Fatal(err)
	}
	sig := pkg.Funcs["join"]
	if sig == nil || !sig.Variadic {
		t.Fatalf("path.Join not surfaced as variadic: %+v", sig)
	}
	last := sig.Params[len(sig.Params)-1]
	el, ok := last.(*types.Con)
	if !ok || el.Name != "String" {
		t.Fatalf("path.Join variadic element = %v, want String (not Slice<String>)", last)
	}
}

// TestLoaderCachesSamePathDir proves REVIEW.md M4: a second Load of the same
// (path, dir) is served from the cache — the identical *Package pointer is returned
// without re-running the expensive packages.Load. Returning the same pointer (not
// merely an equal value) is the observable proof that no second load happened.
func TestLoaderCachesSamePathDir(t *testing.T) {
	l := NewLoader()
	first, err := l.Load("fmt", ".")
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.Load("fmt", ".")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("second Load of same (path, dir) was not cached: got distinct *Package %p vs %p", first, second)
	}
}

// TestLoaderKeyedByDir checks the cache is keyed by (path, dir): the same import
// path loaded from a different directory is a distinct entry, so a project-local
// resolution is never served a hit from another directory's load.
func TestLoaderKeyedByDir(t *testing.T) {
	l := NewLoader()
	a, err := l.Load("fmt", ".")
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Load("fmt", "..")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("Load with a different dir returned the cached entry; cache must key on dir too")
	}
	// But the same (path, dir) as the first call is still a hit.
	again, err := l.Load("fmt", ".")
	if err != nil {
		t.Fatal(err)
	}
	if again != a {
		t.Fatal("repeat Load of the original (path, dir) was not cached")
	}
}

// TestLoaderCachesErrors checks a failing load is cached too (errors are stable for
// a given path/dir, so a second attempt need not re-run packages.Load).
func TestLoaderCachesErrors(t *testing.T) {
	l := NewLoader()
	_, err1 := l.Load("rei.dev/this/does/not/exist", ".")
	if err1 == nil {
		t.Skip("expected the bogus import to fail to load")
	}
	_, err2 := l.Load("rei.dev/this/does/not/exist", ".")
	if err2 == nil || err1.Error() != err2.Error() {
		t.Fatalf("cached error mismatch: %v vs %v", err1, err2)
	}
}

// TestLoaderConcurrent exercises the loader from many goroutines on the same key
// (run with -race): the mutex-guarded cache must serialize map access while loads
// happen outside the lock. A concurrent duplicate load is harmless since *Package
// is read-only.
func TestLoaderConcurrent(t *testing.T) {
	l := NewLoader()
	const n = 16
	results := make(chan *Package, n)
	for range n {
		go func() {
			pkg, err := l.Load("fmt", ".")
			if err != nil {
				results <- nil
				return
			}
			results <- pkg
		}()
	}
	for range n {
		if pkg := <-results; pkg == nil {
			t.Fatal("concurrent Load returned an error")
		}
	}
}

// v builds an anonymous Go variable of type t (a tuple element / parameter).
func v(name string, t gotypes.Type) *gotypes.Var { return gotypes.NewVar(0, nil, name, t) }

func sigOf(params, results []*gotypes.Var, variadic bool) *gotypes.Signature {
	return gotypes.NewSignatureType(nil, nil, nil, gotypes.NewTuple(params...), gotypes.NewTuple(results...), variadic)
}

// TestOpaqueWithReason proves REVIEW.md #19: a function with an unrepresentable
// parameter (here `uintptr`, which has no safe rei type) is kept opaque-with-reason
// rather than dropped to nil. The FnSig survives so the import succeeds, but
// Params/Result are nil and Opaque names the offending parameter precisely — the
// raw material for the call-site diagnostic (vs. the misleading "no exported
// function").
func TestOpaqueWithReason(t *testing.T) {
	p := &Package{Name: "p", Types: map[string]*ForeignType{}}
	// func Bad(p uintptr, n int) int
	fs := p.mapSignature("Bad", sigOf(
		[]*gotypes.Var{v("p", gotypes.Typ[gotypes.Uintptr]), v("n", gotypes.Typ[gotypes.Int])},
		[]*gotypes.Var{v("", gotypes.Typ[gotypes.Int])}, false))
	if fs == nil {
		t.Fatal("opaque function was dropped (nil), want opaque-with-reason")
	}
	if fs.Opaque == "" {
		t.Fatalf("expected opaque, got concrete %+v", fs)
	}
	if fs.Params != nil || fs.Result != nil {
		t.Fatalf("opaque sig should carry nil Params/Result, got %+v", fs)
	}
	if !strings.Contains(fs.Opaque, "parameter 1") || !strings.Contains(fs.Opaque, "uintptr") {
		t.Fatalf("opaque reason %q does not name the offending parameter/type", fs.Opaque)
	}
}

// TestOpaqueResultNamesType checks an unrepresentable RESULT is named in the reason.
func TestOpaqueResultNamesType(t *testing.T) {
	p := &Package{Name: "p", Types: map[string]*ForeignType{}}
	// func Bad(n int) (int, uintptr)
	fs := p.mapSignature("Bad", sigOf(
		[]*gotypes.Var{v("n", gotypes.Typ[gotypes.Int])},
		[]*gotypes.Var{v("", gotypes.Typ[gotypes.Int]), v("", gotypes.Typ[gotypes.Uintptr])}, false))
	if fs.Opaque == "" {
		t.Fatalf("expected opaque, got concrete %+v", fs)
	}
	if !strings.Contains(fs.Opaque, "result 2") || !strings.Contains(fs.Opaque, "uintptr") {
		t.Fatalf("opaque reason %q does not name the offending result/type", fs.Opaque)
	}
}

// TestSupportedSiblingStaysConcrete checks a fully representable sibling is
// surfaced concretely (callable) — the import does not drop everything because one
// function is opaque.
func TestSupportedSiblingStaysConcrete(t *testing.T) {
	p := &Package{Name: "p", Types: map[string]*ForeignType{}}
	fs := p.mapSignature("Good", sigOf(
		[]*gotypes.Var{v("n", gotypes.Typ[gotypes.Int])},
		[]*gotypes.Var{v("", gotypes.Typ[gotypes.Int])}, false))
	if fs.Opaque != "" {
		t.Fatalf("representable function should be concrete, got opaque %q", fs.Opaque)
	}
	if len(fs.Params) != 1 || fs.Result == nil {
		t.Fatalf("representable function mismapped: %+v", fs)
	}
}
