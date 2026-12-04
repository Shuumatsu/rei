// Operator typing (TYPING.md §5, §12, §13.1). Relational/equality operators
// participate in the capability system; arithmetic/bitwise operators require a
// concrete numeric/integer width (the κ grammar has no `Num`). This file is a
// cohesive slice of the checker, extracted from checker.go as a pure move.
package typecheck

import (
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// Operators participate in the capability system. A relational operator requires
// its (unified) operand type to be Ord; an equality operator requires Comparable
// (TYPING.md §5, §13.1; the lowering of CODEGEN.md §3 maps `a:Ord ↦ cmp.Ordered`
// and `a:Comparable ↦ comparable`, so codegen produces a well-typed Go bound). The
// requirement is routed through the same obligation machinery as S-Var, so a rigid
// type variable discharges it from its declared `where` bound and an unbounded one
// is correctly rejected. Arithmetic and bitwise operators are NOT capability-based
// (the κ grammar has no `Num`): they accept only concrete numeric widths and reject
// type variables outright — see requireNumeric / requireIntegral.
var opCapability = map[surface.BinOp]string{
	surface.Lt: capOrd, surface.Gt: capOrd, surface.Le: capOrd, surface.Ge: capOrd,
	surface.Eq: capComparable, surface.Ne: capComparable,
}

func (c *checker) synthBinary(e *surface.Binary) types.Type {
	switch e.Op {
	case surface.Add, surface.Sub, surface.Mul, surface.Quo, surface.Rem:
		t := c.synthOperands(e)
		c.requireNumeric(e, t)
		return t
	case surface.BitAnd, surface.BitOr, surface.BitXor, surface.Shl, surface.Shr:
		t := c.synthOperands(e)
		c.requireIntegral(e, t)
		return t
	case surface.Eq, surface.Ne, surface.Lt, surface.Gt, surface.Le, surface.Ge:
		t := c.synthOperands(e)
		// Push the operator's capability requirement through the same obligation
		// list that S-Var uses, so dischargeObligations + entails decide it once
		// the operand type is solved (and goConstraint lowers the right Go bound).
		start, _ := e.Span()
		c.obligs = append(c.obligs, obligation{t: t, cap: &types.Con{Name: opCapability[e.Op]}, pos: start})
		return types.Bool
	case surface.And, surface.Or:
		c.checkExpr(e.Left, types.Bool)
		c.checkExpr(e.Right, types.Bool)
		return types.Bool
	case surface.Dollar:
		return c.synthApply(e)
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported binary operator %s", e.Op)
		return c.fresh()
	}
}

// synthApply types `f $ x` as its desugaring `f(x)`: `$` is low-precedence
// right-associative function application (SYNTAX.md §8), so it reuses the ordinary
// Call path for both typing and (via Info.Apps) lowering. The caller records e; we
// record the desugared call and return its type. Mirrors synthPipe.
func (c *checker) synthApply(e *surface.Binary) types.Type {
	start, end := e.Span()
	call := &surface.Call{Fn: e.Left, Args: []surface.Expr{e.Right}}
	call.NewSpanInto(start, end)
	c.info.Apps[e] = call
	return c.synthExpr(call)
}

// synthOperands types both sides of a binary operator symmetrically and returns
// their unified type. Synthesis is not biased to the left (REVIEW.md M4): when one
// operand is a bare numeric literal it is widened toward the other operand's type
// (Go emits untyped numeric constants), so `x + 1` and `1 + x` infer identically.
func (c *checker) synthOperands(e *surface.Binary) types.Type {
	if lit, ok := e.Left.(*surface.Literal); ok && isNumericLit(lit) {
		rt := c.synthExpr(e.Right)
		c.checkExpr(e.Left, rt)
		return rt
	}
	lt := c.synthExpr(e.Left)
	c.checkExpr(e.Right, lt)
	return lt
}

func isNumericLit(l *surface.Literal) bool {
	return l.Kind == surface.LitInt || l.Kind == surface.LitFloat
}

// requireNumeric enforces that an arithmetic operand has a concrete numeric width.
// There is no `Num` capability in the κ grammar (TYPING.md §2) and Go has no
// built-in numeric constraint, so a type variable cannot be accepted: that would
// emit `x + y` on a Go type parameter, which the Go compiler rejects. Any integer
// width (Int8…Uint64, Byte) or float width (Float32/Float) is accepted.
func (c *checker) isIntegralType(t types.Type) bool {
	t = types.Force(t)
	if types.IsIntegral(t) {
		return true
	}
	if con, ok := t.(*types.Con); ok && len(con.Args) == 0 {
		if ft := c.foreignTypes[con.Name]; ft != nil && ft.IsIntegral {
			return true
		}
	}
	return false
}

func (c *checker) isFloatingType(t types.Type) bool {
	t = types.Force(t)
	if types.IsFloating(t) {
		return true
	}
	if con, ok := t.(*types.Con); ok && len(con.Args) == 0 {
		if ft := c.foreignTypes[con.Name]; ft != nil && ft.IsFloating {
			return true
		}
	}
	return false
}

func (c *checker) requireNumeric(e surface.Expr, t types.Type) {
	t = types.Force(t)
	if c.isIntegralType(t) || c.isFloatingType(t) {
		return
	}
	start, _ := e.Span()
	switch t.(type) {
	case *types.Var, *types.Meta:
		c.bag.Errorf(start, "arithmetic is not available on a generic type %q; use a concrete numeric type", t)
	default:
		c.bag.Errorf(start, "arithmetic requires a numeric type, found %s", t)
	}
}

// requireIntegral enforces a concrete integer width for bitwise/shift operators.
// Like arithmetic, these have no capability and no Go-generic form, so a type
// variable is rejected rather than silently accepted.
func (c *checker) requireIntegral(e surface.Expr, t types.Type) {
	t = types.Force(t)
	if c.isIntegralType(t) {
		return
	}
	start, _ := e.Span()
	switch t.(type) {
	case *types.Var, *types.Meta:
		c.bag.Errorf(start, "bitwise operators are not available on a generic type %q; use a concrete integer type", t)
	default:
		c.bag.Errorf(start, "bitwise operators require an integer type, found %s", t)
	}
}

func (c *checker) synthUnary(e *surface.Unary) types.Type {
	switch e.Op {
	case surface.Neg:
		t := c.synthExpr(e.X)
		c.requireNumeric(e, t)
		return t
	case surface.Not:
		c.checkExpr(e.X, types.Bool)
		return types.Bool
	case surface.Deref:
		t := types.Force(c.synthExpr(e.X))
		if ref, ok := t.(*types.Ref); ok {
			return ref.Elem
		}
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot dereference a non-reference (type %s)", t)
		return c.fresh()
	case surface.Ref:
		et := c.synthExpr(e.X)
		if e.Mut { // &mut requires a mutable place (S-RefMut)
			mutable, isPlace := c.placeMut(e.X)
			if !isPlace || !mutable {
				start, _ := e.Span()
				c.bag.Errorf(start, "`&mut` requires a mutable place (a `let mut` binding or a field/deref of one)")
			}
		}
		return &types.Ref{Mut: e.Mut, Elem: et}
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported unary operator %s", e.Op)
		return c.fresh()
	}
}

// numericLitFits reports whether a numeric literal can directly take the expected
// base numeric type. Go renders int/float literals as untyped constants, so a
// literal is valid at any same-class width without an explicit conversion.
func (c *checker) numericLitFits(l *surface.Literal, expected types.Type) bool {
	switch l.Kind {
	case surface.LitInt:
		return c.isIntegralType(expected)
	case surface.LitFloat:
		return c.isFloatingType(expected)
	}
	return false
}

func litType(l *surface.Literal) types.Type {
	switch l.Kind {
	case surface.LitInt:
		return types.Int
	case surface.LitFloat:
		return types.Float
	case surface.LitString:
		return types.String
	case surface.LitByte:
		return types.Byte
	case surface.LitBool:
		return types.Bool
	default:
		return types.Unit // ()
	}
}
