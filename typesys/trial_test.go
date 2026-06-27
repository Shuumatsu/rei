package types

import "testing"

// TestTrialCommitsOnSuccess: a trial that succeeds keeps every binding it made.
func TestTrialCommitsOnSuccess(t *testing.T) {
	m := Fresh(1)
	ok := Trial(func() bool {
		return Unify(m, Int) == nil
	})
	if !ok {
		t.Fatalf("trial should have succeeded")
	}
	if m.bound == nil {
		t.Fatalf("a successful trial must commit its bindings; m is still unbound")
	}
	if Force(m) != Type(Int) {
		t.Fatalf("m should be bound to Int, got %s", Force(m))
	}
}

// TestTrialRollsBackOnFailure is the core M1 guarantee: a trial that fails leaves
// every metavariable it touched UNBOUND, even ones it bound successfully before
// the failing step. A partial match must not leak a half-solved inference meta.
func TestTrialRollsBackOnFailure(t *testing.T) {
	m1 := Fresh(1) // will be bound during the trial, then must be rolled back
	m2 := Fresh(2) // never reached
	ok := Trial(func() bool {
		if Unify(m1, Int) != nil { // succeeds, binds m1 -> Int
			return false
		}
		if Unify(Int, Bool) != nil { // fails: no binding, but the trial aborts
			return false
		}
		return Unify(m2, String) == nil
	})
	if ok {
		t.Fatalf("trial should have failed")
	}
	if m1.bound != nil {
		t.Fatalf("a failed trial must roll back m1; it is still bound to %s", Force(m1))
	}
	if m2.bound != nil {
		t.Fatalf("m2 must remain unbound")
	}
}

// TestTrialRollsBackNestedStructure: a binding made deep inside a structural
// unification is also rolled back when a later sibling fails.
func TestTrialRollsBackNestedStructure(t *testing.T) {
	m := Fresh(1)
	// (?m, Int) vs (Bool, String): the first elem binds ?m -> Bool, the second
	// fails (Int vs String). The whole unification fails; ?m must be rolled back.
	a := &Tuple{Elems: []Type{m, Int}}
	b := &Tuple{Elems: []Type{Bool, String}}
	ok := Trial(func() bool { return Unify(a, b) == nil })
	if ok {
		t.Fatalf("trial should have failed on the second element")
	}
	if m.bound != nil {
		t.Fatalf("the partial binding ?m -> Bool must be rolled back; got %s", Force(m))
	}
}

// TestTrialNested: an inner failing trial rolls back only its own bindings; an
// outer that then succeeds keeps the outer's.
func TestTrialNested(t *testing.T) {
	outer := Fresh(1)
	inner := Fresh(2)
	ok := Trial(func() bool {
		if Unify(outer, Int) != nil { // outer binding, kept on overall success
			return false
		}
		failed := Trial(func() bool {
			if Unify(inner, Bool) != nil { // inner binding, must be rolled back
				return false
			}
			return false // force the inner trial to fail
		})
		if failed {
			return false
		}
		return true // outer succeeds
	})
	if !ok {
		t.Fatalf("outer trial should have succeeded")
	}
	if Force(outer) != Type(Int) {
		t.Fatalf("outer binding must be kept, got %s", Force(outer))
	}
	if inner.bound != nil {
		t.Fatalf("the inner failed trial must have rolled back its binding, got %s", Force(inner))
	}
}
