package typecheck

import (
	"strings"
	"testing"
)

func TestUseResultTry(t *testing.T) {
	src := "fn sd(a: Int, b: Int) -> Result<Int, String> { if b == 0 { Err(\"x\") } else { Ok(a / b) } }\n" +
		"fn f(a: Int, b: Int) -> Result<Int, String> {\n" +
		"  use x <- result::try(sd(a, b));\n" +
		"  Ok(x + 1)\n}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("use result::try errored: %s", got)
	}
}

func TestUseOptionThen(t *testing.T) {
	src := "fn half(n: Int) -> Option<Int> { if n % 2 == 0 { Some(n / 2) } else { None } }\n" +
		"fn f(n: Int) -> Option<Int> {\n" +
		"  use a <- option::then(half(n));\n" +
		"  Some(a + 1)\n}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("use option::then errored: %s", got)
	}
}

func TestUseGeneralCallback(t *testing.T) {
	src := "fn with(x: Int, k: fn(Int) -> Int) -> Int { k(x) }\n" +
		"fn f() -> Int {\n  use v <- with(5);\n  v * 2\n}"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("general-form use errored: %s", got)
	}
}

func TestUseNotLastStatement(t *testing.T) {
	src := "fn with(x: Int, k: fn(Int) -> Int) -> Int { k(x) }\n" +
		"fn f() -> Int { use v <- with(5); }"
	if got := checkSrc(t, src); !strings.Contains(got, "last statement") {
		t.Errorf("expected a `use cannot be the last statement` error, got: %q", got)
	}
}

func TestUseResultTypeMismatch(t *testing.T) {
	// The continuation must produce the call's result type.
	src := "fn sd(a: Int, b: Int) -> Result<Int, String> { Ok(a) }\n" +
		"fn f(a: Int, b: Int) -> Result<Int, String> {\n" +
		"  use x <- result::try(sd(a, b));\n" +
		"  x + 1\n}" // returns Int, not Result
	if got := checkSrc(t, src); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a continuation type mismatch, got: %q", got)
	}
}
