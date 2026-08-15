package parser

import (
	"rei.dev/compiler/syntax/token"
	"rei.dev/ir/surface"
)

// The lexer's alphabet mapped onto the surface language's operators. This is the
// only place the two meet: past it a tree node names a production of SYNTAX.md
// §8, and nothing downstream re-inspects a token kind to find out what an
// operator was.

// binOp reports the infix operator a token denotes, and ok=false when the token
// is not one — which is how the Pratt loop decides to stop.
func binOp(k token.Kind) (surface.BinOp, bool) {
	switch k {
	case token.PLUS:
		return surface.Add, true
	case token.MINUS:
		return surface.Sub, true
	case token.STAR:
		return surface.Mul, true
	case token.SLASH:
		return surface.Quo, true
	case token.PERCENT:
		return surface.Rem, true
	case token.EQ:
		return surface.Eq, true
	case token.NEQ:
		return surface.Ne, true
	case token.LT:
		return surface.Lt, true
	case token.LE:
		return surface.Le, true
	case token.GT:
		return surface.Gt, true
	case token.GE:
		return surface.Ge, true
	case token.ANDAND:
		return surface.And, true
	case token.OROR:
		return surface.Or, true
	case token.AMP:
		return surface.BitAnd, true
	case token.PIPE:
		return surface.BitOr, true
	case token.CARET:
		return surface.BitXor, true
	case token.SHL:
		return surface.Shl, true
	case token.SHR:
		return surface.Shr, true
	case token.PIPEGT:
		return surface.PipeOp, true
	case token.DOLLAR:
		return surface.Dollar, true
	default:
		return 0, false
	}
}

// unOp reports the prefix operator a token denotes (SYNTAX.md §8 level 3). `&`
// and `&mut` are both Ref; the parser sets Unary.Mut.
func unOp(k token.Kind) (surface.UnOp, bool) {
	switch k {
	case token.MINUS:
		return surface.Neg, true
	case token.BANG:
		return surface.Not, true
	case token.STAR:
		return surface.Deref, true
	case token.AMP:
		return surface.Ref, true
	default:
		return 0, false
	}
}

// assignOp reports the assignment operator a token denotes (SYNTAX.md §8 level 14).
func assignOp(k token.Kind) (surface.AssignOp, bool) {
	switch k {
	case token.ASSIGN:
		return surface.Assign, true
	case token.PLUSEQ:
		return surface.AddAssign, true
	case token.MINUSEQ:
		return surface.SubAssign, true
	case token.STAREQ:
		return surface.MulAssign, true
	case token.SLASHEQ:
		return surface.QuoAssign, true
	case token.PERCENTEQ:
		return surface.RemAssign, true
	case token.AMPEQ:
		return surface.AndAssign, true
	case token.PIPEEQ:
		return surface.OrAssign, true
	case token.CARETEQ:
		return surface.XorAssign, true
	case token.SHLEQ:
		return surface.ShlAssign, true
	case token.SHREQ:
		return surface.ShrAssign, true
	default:
		return 0, false
	}
}

// litKind reports the literal kind a token denotes. `()` has no token of its
// own: the parser recognizes the empty parenthesis pair and passes surface.LitUnit.
func litKind(k token.Kind) (surface.LitKind, bool) {
	switch k {
	case token.INT:
		return surface.LitInt, true
	case token.FLOAT:
		return surface.LitFloat, true
	case token.STRING:
		return surface.LitString, true
	case token.BYTE:
		return surface.LitByte, true
	case token.TRUE, token.FALSE:
		return surface.LitBool, true
	default:
		return 0, false
	}
}

// binOpInfo is binOp composed with the precedence ladder, for the Pratt loop.
func binOpInfo(k token.Kind) (surface.OpInfo, bool) {
	op, ok := binOp(k)
	if !ok {
		return surface.OpInfo{}, false
	}
	return surface.BinOpInfo(op), true
}
