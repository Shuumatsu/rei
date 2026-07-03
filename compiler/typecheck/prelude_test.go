package typecheck

import (
	"strings"
	"testing"
)

func TestOptionResultConstructors(t *testing.T) {
	if got := checkSrc(t, "fn f() -> Option<Int> { Some(5) }"); got != "" {
		t.Errorf("Some(5) errored: %s", got)
	}
	if got := checkSrc(t, "fn f() -> Result<Int, String> { Ok(5) }"); got != "" {
		t.Errorf("Ok(5) errored: %s", got)
	}
	if got := checkSrc(t, "fn f() -> Result<Int, String> { Err(\"bad\") }"); got != "" {
		t.Errorf("Err errored: %s", got)
	}
	// Matching an Option is exhaustive with Some + None.
	if got := checkSrc(t, "fn f(o: Option<Int>) -> Int { match o { Some(x) -> x, None -> 0 } }"); got != "" {
		t.Errorf("Option match errored: %s", got)
	}
	if got := checkSrc(t, "fn f(o: Option<Int>) -> Int { match o { Some(x) -> x } }"); !strings.Contains(got, "non-exhaustive") {
		t.Errorf("expected a non-exhaustive Option match, got: %q", got)
	}
}

func TestDebugIntrinsics(t *testing.T) {
	// print takes any single value; printf takes heterogeneous args (reiShow is total).
	if got := checkSrc(t, "fn f() -> Unit { debug::print(42) }"); got != "" {
		t.Errorf("debug::print errored: %s", got)
	}
	if got := checkSrc(t, "fn f() -> Unit { debug::printf(\"{} and {}\", 1, true) }"); got != "" {
		t.Errorf("debug::printf errored: %s", got)
	}
	// The `{}` count must match the argument count, checked at compile time.
	if got := checkSrc(t, "fn f() -> Unit { debug::printf(\"{}\", 1, 2) }"); !strings.Contains(got, "placeholder") {
		t.Errorf("expected a placeholder/arg mismatch, got: %q", got)
	}
	if got := checkSrc(t, "fn f() -> Unit { debug::printf(\"{} {}\", 1) }"); !strings.Contains(got, "placeholder") {
		t.Errorf("expected a placeholder/arg mismatch, got: %q", got)
	}
	// Escaped braces are literal text, not holes.
	if got := checkSrc(t, "fn f() -> Unit { debug::printf(\"{{not a hole}}\") }"); got != "" {
		t.Errorf("escaped braces errored: %s", got)
	}
	// A non-literal format is rejected.
	if got := checkSrc(t, "fn f(s: String) -> Unit { debug::printf(s, 1) }"); !strings.Contains(got, "string literal") {
		t.Errorf("expected a string-literal requirement, got: %q", got)
	}
}

func TestClosures(t *testing.T) {
	// A closure checked against an expected function type.
	if got := checkSrc(t, "fn apply(f: fn(Int) -> Int, x: Int) -> Int { f(x) }\nfn g() -> Int { apply(|n| n + 1, 5) }"); got != "" {
		t.Errorf("closure argument errored: %s", got)
	}
	// An annotated closure synthesizes its type.
	if got := checkSrc(t, "fn g() -> Int { let f = |n: Int| n * 2;\n f(21) }"); got != "" {
		t.Errorf("annotated closure errored: %s", got)
	}
}

func TestTuples(t *testing.T) {
	if got := checkSrc(t, "fn f() -> (Int, Bool) { (1, true) }"); got != "" {
		t.Errorf("tuple literal errored: %s", got)
	}
	// Destructuring let and tuple projection.
	if got := checkSrc(t, "fn f(t: (Int, Int)) -> Int { let (a, b) = t;\n a + b + t.0 }"); got != "" {
		t.Errorf("tuple destructuring errored: %s", got)
	}
}

func TestListsAndCombinators(t *testing.T) {
	if got := checkSrc(t, "fn f() -> Slice<Int> { [1, 2, 3] }"); got != "" {
		t.Errorf("list literal errored: %s", got)
	}
	prog := "fn f(xs: Slice<Int>) -> Int { xs |> slice::map(|n| n * 2) |> slice::len }"
	if got := checkSrc(t, prog); got != "" {
		t.Errorf("list pipeline errored: %s", got)
	}
	if got := checkSrc(t, "fn f(o: Option<Int>) -> Option<Int> { option::map(o, |n| n + 1) }"); got != "" {
		t.Errorf("option::map errored: %s", got)
	}
	// Type errors propagate through combinators.
	if got := checkSrc(t, "fn f(xs: Slice<Int>) -> Slice<Bool> { xs |> slice::map(|n| n * 2) }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a result mismatch from slice::map, got: %q", got)
	}
}
