package sema

import (
	"strings"
	"testing"
)

func TestInherentMethod(t *testing.T) {
	src := "type P = { x: Int, y: Int }\nimpl P { fn sum(&self) -> Int { self.x + self.y } }\n" +
		"fn f(p: P) -> Int { p.sum() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("inherent method call errored: %s", got)
	}
}

func TestUnknownMethod(t *testing.T) {
	src := "type P = { x: Int }\nfn f(p: P) -> Int { p.nope() }"
	if got := checkSrc(t, src); !strings.Contains(got, `no method "nope"`) {
		t.Errorf("expected an unknown-method error, got: %q", got)
	}
}

func TestInterfaceImplOnADT(t *testing.T) {
	src := "interface Area { fn area(&self) -> Int }\n" +
		"type Shape = Sq(s: Int) | Rect(w: Int, h: Int)\n" +
		"impl Area for Shape { fn area(&self) -> Int { match self { .Sq(s) -> s * s, .Rect(w, h) -> w * h } } }\n" +
		"fn f(s: Shape) -> Int { s.area() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("interface impl on ADT errored: %s", got)
	}
}

func TestImplMissingMethod(t *testing.T) {
	src := "interface Area { fn area(&self) -> Int }\ntype S = Sq(s: Int)\nimpl Area for S { }"
	if got := checkSrc(t, src); !strings.Contains(got, "missing method") {
		t.Errorf("expected a missing-method error, got: %q", got)
	}
}

func TestImplWrongSignature(t *testing.T) {
	src := "interface Area { fn area(&self) -> Int }\ntype S = Sq(s: Int)\n" +
		"impl Area for S { fn area(&self) -> Bool { true } }"
	if got := checkSrc(t, src); !strings.Contains(got, "result type does not match") {
		t.Errorf("expected a signature-mismatch error, got: %q", got)
	}
}

func TestDeriveGivesCapability(t *testing.T) {
	// derive(Eq) makes a record usable as a Map key (Comparable).
	if got := checkSrc(t, "type K = { id: Int } derive(Eq)\nfn f(m: Map<K, Int>) -> Int { 0 }"); got != "" {
		t.Errorf("derived record should be a valid Map key: %s", got)
	}
	if got := checkSrc(t, "type K = { id: Int }\nfn f(m: Map<K, Int>) -> Int { 0 }"); !strings.Contains(got, "Comparable") {
		t.Errorf("undecorated record should not be Comparable, got: %q", got)
	}
}

func TestMutSelfNeedsMutableReceiver(t *testing.T) {
	src := "type C = { n: Int }\nimpl C { fn bump(&mut self) -> Unit { self.n = self.n + 1 } }\n" +
		"fn f() -> Unit { let c = C { n: 0 }\n c.bump() }"
	if got := checkSrc(t, src); !strings.Contains(got, "mutable place") {
		t.Errorf("expected a &mut-self receiver error on an immutable binding, got: %q", got)
	}
}
