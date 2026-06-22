package sema

import (
	"strings"
	"testing"
)

const colorDecl = "type Color = Red | Green | Blue\n"
const shapeDecl = "type Shape = Circle(radius: Float) | Rect(w: Float, h: Float)\n"

func TestExhaustiveMatchOK(t *testing.T) {
	src := colorDecl + "fn f(c: Color) -> Int { match c { .Red -> 1, .Green -> 2, .Blue -> 3 } }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("exhaustive match errored: %s", got)
	}
}

func TestNonExhaustiveMatch(t *testing.T) {
	src := colorDecl + "fn f(c: Color) -> Int { match c { .Red -> 1, .Green -> 2 } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "non-exhaustive") || !strings.Contains(got, "Blue") {
		t.Errorf("expected a non-exhaustive error naming Blue, got: %q", got)
	}
}

func TestWildcardMakesExhaustive(t *testing.T) {
	src := colorDecl + "fn f(c: Color) -> Int { match c { .Red -> 1, _ -> 0 } }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("wildcard arm should make the match exhaustive, got: %s", got)
	}
}

func TestOrPatternCoverage(t *testing.T) {
	src := colorDecl + "fn f(c: Color) -> Int { match c { .Red | .Green -> 1, .Blue -> 2 } }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("or-pattern should cover Red and Green, got: %s", got)
	}
}

func TestGuardedArmDoesNotCover(t *testing.T) {
	src := colorDecl + "fn f(c: Color, g: Bool) -> Int { match c { .Red -> 1, .Green -> 2, .Blue if g -> 3 } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "non-exhaustive") {
		t.Errorf("a guarded arm must not count toward coverage, got: %q", got)
	}
}

func TestBoolExhaustiveness(t *testing.T) {
	if got := checkSrc(t, "fn f(b: Bool) -> Int { match b { true -> 1, false -> 0 } }"); got != "" {
		t.Errorf("true/false should be exhaustive, got: %s", got)
	}
	if got := checkSrc(t, "fn f(b: Bool) -> Int { match b { true -> 1 } }"); !strings.Contains(got, "non-exhaustive") {
		t.Errorf("missing false should be non-exhaustive, got: %q", got)
	}
}

func TestIntMatchRequiresWildcard(t *testing.T) {
	if got := checkSrc(t, "fn f(n: Int) -> Int { match n { 1 -> 1 } }"); !strings.Contains(got, "non-exhaustive") {
		t.Errorf("a finite set of Int literals is never exhaustive, got: %q", got)
	}
	if got := checkSrc(t, "fn f(n: Int) -> Int { match n { 1 -> 1, _ -> 0 } }"); got != "" {
		t.Errorf("wildcard should make the Int match exhaustive, got: %s", got)
	}
}

func TestConstructorTyping(t *testing.T) {
	// Qualified constructor application checks its argument types.
	if got := checkSrc(t, shapeDecl+"fn f() -> Shape { Shape.Circle(1.0) }"); got != "" {
		t.Errorf("valid constructor errored: %s", got)
	}
	if got := checkSrc(t, shapeDecl+"fn f() -> Shape { Shape.Circle(true) }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a constructor argument mismatch, got: %q", got)
	}
	// Contextual .C resolves its owner from the expected type (C-DotCon).
	if got := checkSrc(t, colorDecl+"fn f() -> Color { .Green }"); got != "" {
		t.Errorf("contextual constructor errored: %s", got)
	}
	// A contextual .C with no expected type is ill-typed.
	if got := checkSrc(t, colorDecl+"fn f() -> Int { let x = .Green\n 0 }"); !strings.Contains(got, "cannot infer") {
		t.Errorf("expected an inference error for bare .Green, got: %q", got)
	}
}
