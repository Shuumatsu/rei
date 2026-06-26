package types

import (
	"errors"
	"fmt"
)

// Force follows a chain of bound unification variables to the representative
// type (the algorithmic realization of STATICS.md §12).
func Force(t Type) Type {
	for {
		m, ok := t.(*Meta)
		if !ok || m.bound == nil {
			return t
		}
		t = m.bound
	}
}

// Fresh creates a new unbound unification variable with the given id.
func Fresh(id int) *Meta { return &Meta{ID: id} }

// Unify makes a and b equal, filling in unification variables. Equality is
// structural identity (STATICS.md §6, C-Refl); the algorithm is first-order with
// an occurs check (STATICS.md §12). It returns a descriptive error on mismatch.
func Unify(a, b Type) error {
	a, b = Force(a), Force(b)
	if a == b {
		return nil
	}
	if am, ok := a.(*Meta); ok {
		return bindMeta(am, b)
	}
	if bm, ok := b.(*Meta); ok {
		return bindMeta(bm, a)
	}

	// Each case asserts b into a fresh name (bc/bf/br/bt) rather than shadowing
	// `b`, so a kind mismatch still reports the real `b` (shadowing left it a nil
	// pointer, which rendered as "<nil>").
	switch a := a.(type) {
	case *Con:
		bc, ok := b.(*Con)
		if !ok || a.Name != bc.Name || len(a.Args) != len(bc.Args) {
			return mismatch(a, b)
		}
		for i := range a.Args {
			if err := Unify(a.Args[i], bc.Args[i]); err != nil {
				return err
			}
		}
		return nil
	case *Fn:
		bf, ok := b.(*Fn)
		if !ok || len(a.Params) != len(bf.Params) {
			return mismatch(a, b)
		}
		for i := range a.Params {
			if err := Unify(a.Params[i], bf.Params[i]); err != nil {
				return err
			}
		}
		return Unify(a.Result, bf.Result)
	case *Ref:
		br, ok := b.(*Ref)
		if !ok || a.Mut != br.Mut {
			return mismatch(a, b)
		}
		return Unify(a.Elem, br.Elem)
	case *Tuple:
		bt, ok := b.(*Tuple)
		if !ok || len(a.Elems) != len(bt.Elems) {
			return mismatch(a, b)
		}
		for i := range a.Elems {
			if err := Unify(a.Elems[i], bt.Elems[i]); err != nil {
				return err
			}
		}
		return nil
	case *Var:
		// Rigid variables unify only with the identical variable.
		if a != b {
			return mismatch(a, b)
		}
		return nil
	default:
		return mismatch(a, b)
	}
}

func bindMeta(m *Meta, t Type) error {
	if occurs(m, t) {
		return fmt.Errorf("infinite type: %s occurs in %s", m, t)
	}
	m.bound = t
	return nil
}

// occurs reports whether m appears within t (the occurs check).
func occurs(m *Meta, t Type) bool {
	t = Force(t)
	switch t := t.(type) {
	case *Meta:
		return t == m
	case *Con:
		for _, a := range t.Args {
			if occurs(m, a) {
				return true
			}
		}
	case *Fn:
		for _, p := range t.Params {
			if occurs(m, p) {
				return true
			}
		}
		return occurs(m, t.Result)
	case *Ref:
		return occurs(m, t.Elem)
	case *Tuple:
		for _, e := range t.Elems {
			if occurs(m, e) {
				return true
			}
		}
	}
	return false
}

// Equal reports whether a and b are the same type, structurally and without
// mutating any unification variable (rigid Vars and unsolved Metas compare by
// identity). Used where a non-binding comparison is needed — e.g. matching a
// declared bound against a required capability.
func Equal(a, b Type) bool {
	a, b = Force(a), Force(b)
	switch a := a.(type) {
	case *Con:
		b, ok := b.(*Con)
		if !ok || a.Name != b.Name || len(a.Args) != len(b.Args) {
			return false
		}
		for i := range a.Args {
			if !Equal(a.Args[i], b.Args[i]) {
				return false
			}
		}
		return true
	case *Var:
		bv, ok := b.(*Var)
		return ok && a == bv
	case *Meta:
		bm, ok := b.(*Meta)
		return ok && a == bm
	case *Fn:
		b, ok := b.(*Fn)
		if !ok || len(a.Params) != len(b.Params) {
			return false
		}
		for i := range a.Params {
			if !Equal(a.Params[i], b.Params[i]) {
				return false
			}
		}
		return Equal(a.Result, b.Result)
	case *Ref:
		b, ok := b.(*Ref)
		return ok && a.Mut == b.Mut && Equal(a.Elem, b.Elem)
	case *Tuple:
		b, ok := b.(*Tuple)
		if !ok || len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !Equal(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func mismatch(a, b Type) error {
	return fmt.Errorf("type mismatch: expected %s, found %s", a, b)
}

// ErrMismatch is returned (wrapped) on a unification failure.
var ErrMismatch = errors.New("type mismatch")
