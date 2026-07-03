package typecheck

import (
	"strings"
	"testing"
)

func TestGenericFunction(t *testing.T) {
	if got := checkSrc(t, "fn id(x: a) -> a { x }\nfn f() -> Int { id(42) }"); got != "" {
		t.Errorf("generic identity failed: %s", got)
	}
	// Instantiation must be consistent: id used at one type per call is fine,
	// but a binding is monomorphic.
	if got := checkSrc(t, "fn id(x: a) -> a { x }\nfn f() -> Bool { id(42) }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected Int/Bool mismatch, got: %q", got)
	}
}

func TestWFMapKeyBound(t *testing.T) {
	// Declaring k: Comparable satisfies Map's WF obligation.
	if got := checkSrc(t, "fn size(m: Map<k, v>) -> Int where k: Comparable { 0 }"); got != "" {
		t.Errorf("Map with Comparable key errored: %s", got)
	}
	// Ord ⊇ Comparable (E-OrdCmp), so an Ord key also satisfies it.
	if got := checkSrc(t, "fn size(m: Map<k, v>) -> Int where k: Ord { 0 }"); got != "" {
		t.Errorf("Map with Ord key errored: %s", got)
	}
	// Without any bound the obligation is unmet.
	if got := checkSrc(t, "fn size(m: Map<k, v>) -> Int { 0 }"); !strings.Contains(got, "Comparable") {
		t.Errorf("expected a missing-Comparable error, got: %q", got)
	}
}

func TestCallSiteBounds(t *testing.T) {
	pick := "fn pick(x: t) -> t where t: Ord { x }\n"
	// Int satisfies Ord.
	if got := checkSrc(t, pick+"fn f() -> Int { pick(5) }"); got != "" {
		t.Errorf("pick(5) errored: %s", got)
	}
	// Bool does not satisfy Ord.
	if got := checkSrc(t, pick+"fn f() -> Bool { pick(true) }"); !strings.Contains(got, "does not satisfy Ord") {
		t.Errorf("expected an Ord violation, got: %q", got)
	}
}

func TestBoundForwarding(t *testing.T) {
	// A function may forward its own bounded variable to a bounded callee.
	src := "fn pick(x: t) -> t where t: Ord { x }\n" +
		"fn pick2(x: u) -> u where u: Ord { pick(x) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("forwarding an Ord bound errored: %s", got)
	}
	// But forwarding a weaker bound is rejected.
	bad := "fn pick(x: t) -> t where t: Ord { x }\n" +
		"fn pick2(x: u) -> u where u: Eq { pick(x) }"
	if got := checkSrc(t, bad); !strings.Contains(got, "Ord") {
		t.Errorf("expected an Ord violation forwarding an Eq-only var, got: %q", got)
	}
}

// REVIEW #13: a type-variable name that is not introduced by a function signature
// (i.e. not in c.tvars) is undefined in a `let`/ascription/fn-type annotation. It
// must produce a clear "undefined type variable" error — never a fresh rigid Var,
// which gave two occurrences of `a` distinct identities ("expected a, found a").
func TestFreeTypeVariableIsUndefined(t *testing.T) {
	cases := []struct{ name, src string }{
		{"let annotation", "fn f(n: Int) -> Int {\n  let x: a = n;\n  x\n}"},
		{"ascription", "fn f() -> Int { (5 : a) }"},
		{"fn-type annotation", "fn f() -> Int {\n  let g: fn(a) -> a = |x| x;\n  0\n}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := checkSrc(t, tc.src)
			if !strings.Contains(got, `undefined type variable "a"`) {
				t.Errorf("expected an undefined-type-variable error, got: %q", got)
			}
			// The self-contradictory message must never appear.
			if strings.Contains(got, "expected a, found a") {
				t.Errorf("free type var still produces the self-contradictory message: %q", got)
			}
		})
	}
}

// REVIEW #14: a `where` bound must name a built-in capability or a known interface.
// An undefined name or a non-interface type (record/ADT) is rejected, so codegen no
// longer silently drops the unknown constraint to `any`.
func TestWhereBoundMustBeKnown(t *testing.T) {
	// Undefined name.
	if got := checkSrc(t, "fn f(x: t) -> t where t: Bogus { x }"); !strings.Contains(got, `unknown capability or interface "Bogus" in a where bound`) {
		t.Errorf("expected an unknown-bound error for Bogus, got: %q", got)
	}
	// A record type is not a capability/interface.
	rec := "type R = { x: Int }\n"
	if got := checkSrc(t, rec+"fn f(x: t) -> t where t: R { x }"); !strings.Contains(got, `unknown capability or interface "R" in a where bound`) {
		t.Errorf("expected an unknown-bound error for a record type, got: %q", got)
	}
	// A `where` on a type declaration is validated too.
	if got := checkSrc(t, "type Box<a> where a: Bogus = MkBox(a)"); !strings.Contains(got, `unknown capability or interface "Bogus" in a where bound`) {
		t.Errorf("expected an unknown-bound error on a type decl, got: %q", got)
	}
	// A built-in capability is still accepted.
	if got := checkSrc(t, "fn f(x: t) -> t where t: Ord { x }"); got != "" {
		t.Errorf("a built-in capability bound should type-check, got: %q", got)
	}
	// A real interface is still accepted.
	iface := "interface Drawable { fn draw(&self) -> Int }\n"
	if got := checkSrc(t, iface+"fn f(x: t) -> Int where t: Drawable { x.draw() }"); got != "" {
		t.Errorf("a real-interface bound should type-check, got: %q", got)
	}
}
