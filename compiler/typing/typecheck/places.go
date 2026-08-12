// Places and mutability (STATICS.md §10). Assignment requires a mutable l-value;
// mutability flows through field/index projections and is granted by deref of a
// &mut. This file is a cohesive slice of the checker, extracted from checker.go as a
// pure move.
package typecheck

import (
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

func (c *checker) checkAssign(s *ast.AssignStmt) {
	lt := c.synthExpr(s.LValue)
	// A range slice `s[a..b]` is a value (a fresh, aliasing slice header), not an
	// assignable location; the parser already rejects it as a non-lvalue chain, so
	// it never reaches here. Assign to an element (`s[i] = v`) or take a `&mut`
	// view instead.
	mutable, isPlace := c.placeMut(s.LValue)
	start, _ := s.Span()
	if !isPlace {
		c.bag.Errorf(start, "the left-hand side of an assignment must be an assignable place")
	} else if !mutable {
		c.bag.Errorf(start, "cannot assign to an immutable location (declare the binding `let mut`, or assign through a `&mut`)")
	}
	c.checkExpr(s.Value, lt) // `lv op= e` is checked as `lv = lv op e` (DYNAMICS.md §1)
}

// placeMut reports whether lv denotes an l-value place and, if so, whether that
// place is mutable (STATICS.md §10). Mutability flows through field/index
// projections and is granted by deref of a &mut.
func (c *checker) placeMut(lv ast.Expr) (mutable, isPlace bool) {
	switch lv := lv.(type) {
	case *ast.Ident:
		if b, ok := c.lookup(lv.Name); ok {
			return b.mut, true // Pl-Var
		}
		return false, false
	case *ast.Paren:
		return c.placeMut(lv.X)
	case *ast.FieldAccess:
		return c.projMut(lv.Recv) // Pl-Fld (with auto-deref through a reference)
	case *ast.TupleField:
		return c.projMut(lv.Recv)
	case *ast.Index:
		return c.projMut(lv.Recv)
	case *ast.SliceExpr:
		// A range slice borrows its receiver: `&mut s[a..b]` is a mutable view iff
		// `s` is a mutable place (the reslice aliases s's backing array).
		return c.projMut(lv.Recv)
	case *ast.Unary:
		if lv.Op == token.STAR { // *lv: mutable iff ty(lv) = &mut τ (Pl-Deref)
			if ref, ok := types.Force(c.info.Types[lv.X]).(*types.Ref); ok {
				return ref.Mut, true
			}
			return false, true
		}
	}
	return false, false
}

// projMut gives the mutability of a projection's receiver, accounting for the
// implicit deref of a reference: a field/index reached through a &mut is mutable,
// through a shared & is not, and otherwise it inherits the receiver's mutability.
func (c *checker) projMut(recv ast.Expr) (mutable, isPlace bool) {
	if ref, ok := types.Force(c.info.Types[recv]).(*types.Ref); ok {
		return ref.Mut, true
	}
	return c.placeMut(recv)
}
