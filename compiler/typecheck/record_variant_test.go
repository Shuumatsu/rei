package typecheck

import (
	"strings"
	"testing"
)

// A sum mixing a positional variant and a record-form variant.
const recVariantDecl = "type Shape = Circle(Int) | Rect { width: Int, height: Int }\n"

func TestRecordVariantConstructAndMatch(t *testing.T) {
	src := recVariantDecl +
		"fn area(s: Shape) -> Int { match s { .Circle(r) -> r * r, .Rect { width, height } -> width * height } }\n" +
		"fn f() -> Int { area(Shape::Rect { width: 3, height: 4 }) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("record-variant construct/match errored: %s", got)
	}
}

func TestRecordVariantFormMismatch(t *testing.T) {
	// Positional application of a record variant is rejected.
	if got := checkSrc(t, recVariantDecl+"fn f() -> Shape { Shape::Rect(3, 4) }"); !strings.Contains(got, "record variant") {
		t.Errorf("expected a record-variant form error, got: %q", got)
	}
	// Record-form application of a positional variant is rejected.
	if got := checkSrc(t, recVariantDecl+"fn f() -> Shape { Shape::Circle { radius: 1 } }"); !strings.Contains(got, "positional fields") {
		t.Errorf("expected a positional-form error, got: %q", got)
	}
}

func TestRecordVariantFieldErrors(t *testing.T) {
	if got := checkSrc(t, recVariantDecl+"fn f() -> Shape { Shape::Rect { width: 3 } }"); !strings.Contains(got, "missing field") {
		t.Errorf("expected a missing-field error, got: %q", got)
	}
	if got := checkSrc(t, recVariantDecl+"fn f() -> Shape { Shape::Rect { width: 3, height: 4, depth: 5 } }"); !strings.Contains(got, "no field") {
		t.Errorf("expected an unknown-field error, got: %q", got)
	}
	if got := checkSrc(t, recVariantDecl+"fn f() -> Shape { Shape::Rect { width: true, height: 4 } }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a field type mismatch, got: %q", got)
	}
}

func TestRecordDestructuringPattern(t *testing.T) {
	if got := checkSrc(t, "type Point = { x: Int, y: Int }\nfn sum(p: Point) -> Int { match p { { x, y } -> x + y } }"); got != "" {
		t.Errorf("record destructuring pattern errored: %s", got)
	}
	if got := checkSrc(t, "type Point = { x: Int, y: Int }\nfn f(p: Point) -> Int { match p { { x, z } -> x } }"); !strings.Contains(got, "no field") {
		t.Errorf("expected a no-field error for record pattern, got: %q", got)
	}
}
