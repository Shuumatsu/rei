package sema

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
