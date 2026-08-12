package typecheck

import (
	"strings"
	"testing"
)

// TestFFIVariadicTypeChecks proves REVIEW.md #18 at the type level: a variadic Go
// function (fmt.Printf) now surfaces and type-checks, and variadics are a CALL-SITE
// feature — the trailing `...any` accepts 0+ ordinary args each coerced to the
// element type Dynamic (DYNAMICS §6). So `fmt.printf(fmt, a, b)` with ordinary
// trailing args of mixed concrete type checks. (Result is the raw (Int,
// Option<Error>) tuple — DYNAMICS §6 does not auto-fold conventions — so it is
// bound, not used as Unit.)
func TestFFIVariadicTypeChecks(t *testing.T) {
	src := "import \"fmt\"\n" +
		"fn f() -> Unit {\n" +
		"  let _ = fmt::println(\"hello\");\n" +
		"  let _ = fmt::println(\"a\", \"b\");\n" +
		"  let _ = fmt::println(1, \"two\", true);\n" +
		"  let _ = fmt::println();\n" +
		"  let _ = fmt::printf(\"n=%d\\n\", 7)\n" +
		"}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("variadic fmt calls with ordinary args should type-check, got: %s", got)
	}
}

// TestFFIVariadicArity checks the surfaced variadic function's call-site arity: the
// fixed leading parameters are required, but the trailing variadic accepts 0+ args
// (DYNAMICS §6). printf has one fixed param (the format), so a zero-arg call is an
// arity error naming the minimum.
func TestFFIVariadicArity(t *testing.T) {
	src := "import \"fmt\"\n" +
		"fn f() -> Unit { let _ = fmt::printf(); }"
	if got := checkSrc(t, src); !strings.Contains(got, "expects at least 1 argument") {
		t.Errorf("expected an at-least-1 arity error for variadic printf, got: %q", got)
	}
}

// TestDynamicIsUniversalCoercionTarget proves Part A of REVIEW.md #18: Dynamic is
// the top of the FFI boundary — EVERY concrete rei type coerces into it (in Go
// every value is assignable to `any`), in both let-binding/ascription and argument
// position. The reverse (Dynamic → T) is NOT implicit; that still needs `as<T>`.
func TestDynamicIsUniversalCoercionTarget(t *testing.T) {
	// Assignment position: an Int and a String both coerce into a Dynamic binding.
	if got := checkSrc(t, "fn f() -> Unit { let _: Dynamic = 5; }"); got != "" {
		t.Errorf("Int should coerce to a Dynamic binding, got: %s", got)
	}
	if got := checkSrc(t, "fn f() -> Unit { let _: Dynamic = \"hi\"; }"); got != "" {
		t.Errorf("String should coerce to a Dynamic binding, got: %s", got)
	}
	// Argument position: a fn(Dynamic) accepts an Int, a String, and a Bool.
	src := "fn want(d: Dynamic) -> Unit { let _ = d; }\n" +
		"fn f() -> Unit {\n" +
		"  want(5);\n" +
		"  want(\"hi\");\n" +
		"  want(true)\n" +
		"}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("concrete values should coerce into a Dynamic parameter, got: %s", got)
	}
	// Soundness guard: the reverse direction is NOT implicit — a Dynamic value does
	// not silently flow into a concrete Int parameter.
	rev := "fn want(n: Int) -> Unit { let _ = n; }\n" +
		"fn f(d: Dynamic) -> Unit { want(d) }"
	if got := checkSrc(t, rev); got == "" {
		t.Error("Dynamic should NOT implicitly coerce to a concrete Int (needs as<T>)")
	}
}

// TestFFIOpaqueImportSucceeds proves REVIEW.md #19: importing a package that
// contains a function with an unrepresentable result (runtime.Caller returns a
// uintptr) still succeeds, and a supported sibling (runtime.NumCPU → numCPU) is
// callable.
func TestFFIOpaqueImportSucceeds(t *testing.T) {
	src := "import \"runtime\"\nfn f() -> Int { runtime.numCPU() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("import with an opaque sibling should succeed and let numCPU resolve, got: %s", got)
	}
}

// TestFFIOpaqueCallPreciseDiagnostic proves the call-site message for an opaque
// function names the offending result/type precisely, and is NOT the misleading
// "has no exported function" (runtime.Caller's result 1 is a uintptr).
func TestFFIOpaqueCallPreciseDiagnostic(t *testing.T) {
	src := "import \"runtime\"\nfn f() -> Int { let _ = runtime.caller(0);\n  0 }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "cannot call runtime.caller") {
		t.Fatalf("expected a precise 'cannot call runtime.caller' diagnostic, got: %q", got)
	}
	if !strings.Contains(got, "uintptr") {
		t.Fatalf("diagnostic should name the offending type uintptr, got: %q", got)
	}
	if strings.Contains(got, "has no exported function") {
		t.Fatalf("regressed to misleading 'has no exported function', got: %q", got)
	}
}
