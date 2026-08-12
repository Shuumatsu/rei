package ast

import "rei.dev/compiler/base/token"

// Operator-properties table: the single source of truth for operator precedence
// and associativity, mirroring GRAMMAR.md §8. Both the Pratt parser
// (syntax/parser) and the formatter (this package) consume it, so the precedence
// ladder is encoded exactly once.
//
// Precedence is expressed as a binding power: higher binds tighter. The values
// are spaced by ten so a right operand can be parsed at prec+1 without colliding
// with the next level. Postfix (level 2 in §8) and atoms sit above any operator
// here; their precedences are exposed for the formatter as PrecPostfix/PrecAtom.

// Assoc is the associativity of a binary operator (GRAMMAR.md §8).
type Assoc int

const (
	// AssocNone marks a non-associative operator: it does not chain, and the
	// parser rejects `a == b == c` (comparison, §8 level 10).
	AssocNone Assoc = iota
	// AssocLeft marks a left-associative operator: `a - b - c` is `(a - b) - c`.
	AssocLeft
	// AssocRight marks a right-associative operator (e.g. assignment, §8 level
	// 14, handled at the statement level).
	AssocRight
)

// OpInfo is the precedence and associativity of an operator.
type OpInfo struct {
	Prec  int
	Assoc Assoc
}

// Precedence ladder (GRAMMAR.md §8), highest binds tightest. Binary levels run
// from PrecDollar (loosest) to PrecMul (tightest); prefix, postfix, and atoms sit
// above them.
const (
	PrecDollar  = 5   // $             (§8 level 14, right-assoc; loosest binary op)
	PrecPipe    = 10  // |>            (§8 level 13)
	PrecOr      = 20  // ||            (§8 level 12)
	PrecAnd     = 30  // &&            (§8 level 11)
	PrecCompare = 40  // == != < > <= >= (§8 level 10, non-associative)
	PrecBitOr   = 50  // |             (§8 level 9)
	PrecBitXor  = 60  // ^             (§8 level 8)
	PrecBitAnd  = 70  // &             (§8 level 7)
	PrecShift   = 80  // << >>         (§8 level 6)
	PrecAdd     = 90  // + -           (§8 level 5)
	PrecMul     = 100 // * / %         (§8 level 4)
	PrecPrefix  = 110 // unary - ! * & &mut (§8 level 3)
	PrecPostfix = 120 // call/index/field/method (§8 level 2)
	PrecAtom    = 130 // paths, literals, (…), […], {…} (§8 level 1)
)

// BinOpInfo returns the precedence and associativity of k as a binary operator,
// or ok=false if k is not a binary operator. `|>` is reported here as a binary
// operator even though the parser builds an *ast.Pipe rather than an *ast.Binary
// for it.
func BinOpInfo(k token.Kind) (OpInfo, bool) {
	switch k {
	case token.DOLLAR:
		return OpInfo{PrecDollar, AssocRight}, true
	case token.PIPEGT:
		return OpInfo{PrecPipe, AssocLeft}, true
	case token.OROR:
		return OpInfo{PrecOr, AssocLeft}, true
	case token.ANDAND:
		return OpInfo{PrecAnd, AssocLeft}, true
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		return OpInfo{PrecCompare, AssocNone}, true
	case token.PIPE:
		return OpInfo{PrecBitOr, AssocLeft}, true
	case token.CARET:
		return OpInfo{PrecBitXor, AssocLeft}, true
	case token.AMP:
		return OpInfo{PrecBitAnd, AssocLeft}, true
	case token.SHL, token.SHR:
		return OpInfo{PrecShift, AssocLeft}, true
	case token.PLUS, token.MINUS:
		return OpInfo{PrecAdd, AssocLeft}, true
	case token.STAR, token.SLASH, token.PERCENT:
		return OpInfo{PrecMul, AssocLeft}, true
	default:
		return OpInfo{}, false
	}
}

// UnOpInfo returns the precedence of k as a prefix (unary) operator, or
// ok=false if k is not a prefix operator (GRAMMAR.md §8 level 3).
func UnOpInfo(k token.Kind) (OpInfo, bool) {
	switch k {
	case token.MINUS, token.BANG, token.STAR, token.AMP:
		return OpInfo{PrecPrefix, AssocNone}, true
	default:
		return OpInfo{}, false
	}
}
