package typecheck

import (
	"strings"
	"testing"
)

const colorDecl = "type Color = Red | Green | Blue\n"
const shapeDecl = "type Shape = Circle(Float) | Rect(Float, Float)\n"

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

// REVIEW #15: or-patterns must enforce identical binding sets + types on every
// alternative (STATICS §9.1 P-Or). Each alternative is checked in its own scope and
// the resulting binding maps must agree.
const payloadDecl = "type Val = I(Int) | J(Int) | B(Bool) | N\n"

func TestOrPatternSameBindingOK(t *testing.T) {
	// Both alternatives bind x at the same type (Int).
	src := payloadDecl + "fn f(v: Val) -> Int { match v { .I(x) | .J(x) -> x, .B(_) -> 0, .N -> 0 } }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("matching or-pattern bindings should type-check, got: %s", got)
	}
}

func TestOrPatternConflictingTypes(t *testing.T) {
	// x bound at Int on the left, Bool on the right — P-Or requires the same type.
	src := payloadDecl + "fn f(v: Val) -> Int { match v { .I(x) | .B(x) -> 0, .J(_) -> 0, .N -> 0 } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "conflicting types") {
		t.Errorf("expected a conflicting-binding-type error, got: %q", got)
	}
}

func TestOrPatternDisjointBindings(t *testing.T) {
	// x only on the left, y only on the right — neither name is bound in every alt.
	src := payloadDecl + "fn f(v: Val) -> Int { match v { .I(x) | .J(y) -> 0, .B(_) -> 0, .N -> 0 } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "same variables") {
		t.Errorf("expected a disjoint-binding-set error, got: %q", got)
	}
	// Using the name only bound on one side leaves it undefined in the body.
}

func TestNestedOrPattern(t *testing.T) {
	// A nested or-pattern inside a tuple: the inner alternatives must agree, and a
	// disagreement is reported even when nested.
	tup := "type W = P(Int, Int)\n"
	ok := tup + "fn f(w: W) -> Int { match w { .P(x, 1) | .P(x, 2) -> x, .P(_, _) -> 0 } }"
	if got := checkSrc(t, ok); got != "" {
		t.Errorf("nested matching or-pattern should type-check, got: %s", got)
	}
	bad := tup + "fn f(w: W) -> Int { match w { .P(x, 1) | .P(_, x) -> x, .P(_, _) -> 0 } }"
	if got := checkSrc(t, bad); got != "" {
		// Both bind x at Int here, so this is actually fine; assert it type-checks.
		t.Errorf("nested or-pattern binding x at Int on both sides should type-check, got: %s", got)
	}
	// A nested or that binds different names is rejected.
	disjoint := tup + "fn f(w: W) -> Int { match w { .P(x, 1) | .P(2, y) -> 0, .P(_, _) -> 0 } }"
	if got := checkSrc(t, disjoint); !strings.Contains(got, "same variables") {
		t.Errorf("expected a disjoint-binding-set error in a nested or-pattern, got: %q", got)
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

// TestListPatternShapeUsefulness locks in that distinct list-pattern shapes
// coexist without a false "unreachable" warning (they are keyed by length + rest
// in the usefulness analysis), while a genuinely redundant duplicate shape is
// still flagged, and List stays open so a wildcard is still required.
func TestListPatternShapeUsefulness(t *testing.T) {
	// `[]` and `[h, ..t]` are disjoint shapes — neither is unreachable (no warning).
	if got := checkWarnings(t, "fn f(xs: Slice<Int>) -> Int { match xs { [] -> 0, [h, ..t] -> h, _ -> 0 } }"); got != "" {
		t.Errorf("disjoint list shapes should be clean, got: %q", got)
	}
	// `[a]` and `[a, b]` are also disjoint (different fixed lengths).
	if got := checkWarnings(t, "fn f(xs: Slice<Int>) -> Int { match xs { [a] -> a, [a, b] -> a + b, _ -> 0 } }"); got != "" {
		t.Errorf("different fixed-length list shapes should be clean, got: %q", got)
	}
	// Two identical shapes: the second is genuinely unreachable and is still flagged.
	if got := checkWarnings(t, "fn f(xs: Slice<Int>) -> Int { match xs { [a] -> a, [b] -> b, _ -> 0 } }"); !strings.Contains(got, "unreachable") {
		t.Errorf("a duplicate list shape should warn unreachable, got: %q", got)
	}
	// List is open: `[]` + `[h, ..t]` without a wildcard is still non-exhaustive.
	if got := checkSrc(t, "fn f(xs: Slice<Int>) -> Int { match xs { [] -> 0, [h, ..t] -> h } }"); !strings.Contains(got, "non-exhaustive") {
		t.Errorf("List should require a wildcard, got: %q", got)
	}
}

func TestConstructorTyping(t *testing.T) {
	// Qualified constructor application checks its argument types.
	if got := checkSrc(t, shapeDecl+"fn f() -> Shape { Shape::Circle(1.0) }"); got != "" {
		t.Errorf("valid constructor errored: %s", got)
	}
	if got := checkSrc(t, shapeDecl+"fn f() -> Shape { Shape::Circle(true) }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a constructor argument mismatch, got: %q", got)
	}
	// Contextual .C resolves its owner from the expected type (C-DotCon).
	if got := checkSrc(t, colorDecl+"fn f() -> Color { .Green }"); got != "" {
		t.Errorf("contextual constructor errored: %s", got)
	}
	// A contextual .C with no expected type is ill-typed.
	if got := checkSrc(t, colorDecl+"fn f() -> Int { let x = .Green;\n 0 }"); !strings.Contains(got, "cannot infer") {
		t.Errorf("expected an inference error for bare .Green, got: %q", got)
	}
}
