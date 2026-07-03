package typecheck

import (
	"strings"
	"testing"
)

func TestMutability(t *testing.T) {
	// Plain assignment to an immutable binding is rejected.
	if got := checkSrc(t, "fn f() -> Int { let x = 1;\n x = 2;\n x }"); !strings.Contains(got, "immutable") {
		t.Errorf("expected an immutability error, got: %q", got)
	}
	// `let mut` permits assignment and compound assignment.
	if got := checkSrc(t, "fn f() -> Int { let mut x = 1;\n x += 2;\n x = x * 2;\n x }"); got != "" {
		t.Errorf("mutable assignment errored: %s", got)
	}
}

func TestReferences(t *testing.T) {
	// &mut requires a mutable place.
	if got := checkSrc(t, "fn f() -> Int { let x = 1;\n let r = &mut x\n *r; }"); !strings.Contains(got, "mutable place") {
		t.Errorf("expected a &mut-immutable error, got: %q", got)
	}
	// &mut of a `let mut`, then deref-assign through it.
	if got := checkSrc(t, "fn f(r: &mut Int) -> Unit { *r = 99; }"); got != "" {
		t.Errorf("deref-assign through &mut errored: %s", got)
	}
	// Writing a field through a &mut parameter is allowed even though the binding
	// itself is immutable.
	field := "type C = { v: Int }\nfn bump(c: &mut C) -> Unit { c.v = c.v + 1; }"
	if got := checkSrc(t, field); got != "" {
		t.Errorf("field write through &mut errored: %s", got)
	}
	// Writing through a shared & is rejected.
	shared := "type C = { v: Int }\nfn bad(c: &C) -> Unit { c.v = 0; }"
	if got := checkSrc(t, shared); !strings.Contains(got, "immutable") {
		t.Errorf("expected a write-through-shared-ref error, got: %q", got)
	}
}

func TestPipeTyping(t *testing.T) {
	prog := "fn double(x: Int) -> Int { x * 2 }\nfn add(x: Int, y: Int) -> Int { x + y }\n"
	if got := checkSrc(t, prog+"fn f() -> Int { 3 |> double }"); got != "" {
		t.Errorf("pipe to unary fn errored: %s", got)
	}
	if got := checkSrc(t, prog+"fn f() -> Int { 3 |> add(4) }"); got != "" {
		t.Errorf("pipe to fn with extra arg errored: %s", got)
	}
	if got := checkSrc(t, prog+"fn f() -> Bool { 3 |> double }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a result mismatch, got: %q", got)
	}
}

func TestIfLetTyping(t *testing.T) {
	prog := "type Opt = Has(Int) | Empty\n"
	if got := checkSrc(t, prog+"fn f(o: Opt) -> Int { if let .Has(x) = o { x } else { 0 } }"); got != "" {
		t.Errorf("if-let errored: %s", got)
	}
}
