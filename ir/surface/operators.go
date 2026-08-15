package surface

import "fmt"

// The operators of the surface language and their precedence (SYNTAX.md §8).
//
// An operator is named by the production it comes from, not by the token the
// lexer produced for it: `+` reaches the tree as Add whatever spelling or
// tokenization produced it, and a field of type BinOp cannot hold `fn`. The map
// from a token to one of these belongs to the parser, and is the whole of what
// the tree knows about lexing.
//
// Precedence is expressed as a binding power: higher binds tighter. The values
// are spaced by ten so a right operand can be parsed at prec+1 without colliding
// with the next level. Postfix (level 2 in §8) and atoms sit above any operator
// here; their precedences are exposed for the formatter as PrecPostfix/PrecAtom.

// BinOp is an infix operator (SYNTAX.md §8).
type BinOp uint8

const (
	Add    BinOp = iota // +
	Sub                 // -
	Mul                 // *
	Quo                 // /
	Rem                 // %
	Eq                  // ==
	Ne                  // !=
	Lt                  // <
	Le                  // <=
	Gt                  // >
	Ge                  // >=
	And                 // &&
	Or                  // ||
	BitAnd              // &
	BitOr               // |
	BitXor              // ^
	Shl                 // <<
	Shr                 // >>
	PipeOp              // |>  — infix for precedence, but its own node
	Dollar              // $
)

var binOpText = [...]string{
	Add: "+", Sub: "-", Mul: "*", Quo: "/", Rem: "%",
	Eq: "==", Ne: "!=", Lt: "<", Le: "<=", Gt: ">", Ge: ">=",
	And: "&&", Or: "||",
	BitAnd: "&", BitOr: "|", BitXor: "^", Shl: "<<", Shr: ">>",
	PipeOp: "|>", Dollar: "$",
}

func (o BinOp) String() string {
	if int(o) < len(binOpText) {
		return binOpText[o]
	}
	return fmt.Sprintf("BinOp(%d)", uint8(o))
}

// UnOp is a prefix operator (SYNTAX.md §8 level 3). Ref covers both `&` and
// `&mut`; Unary.Mut selects.
type UnOp uint8

const (
	Neg   UnOp = iota // -
	Not               // !
	Deref             // *
	Ref               // & / &mut
)

var unOpText = [...]string{Neg: "-", Not: "!", Deref: "*", Ref: "&"}

func (o UnOp) String() string {
	if int(o) < len(unOpText) {
		return unOpText[o]
	}
	return fmt.Sprintf("UnOp(%d)", uint8(o))
}

// AssignOp is the operator of an assignment statement (SYNTAX.md §8 level 14).
// Assign is plain `=`; the rest are the compound forms elaboration rewrites.
type AssignOp uint8

const (
	Assign    AssignOp = iota // =
	AddAssign                 // +=
	SubAssign                 // -=
	MulAssign                 // *=
	QuoAssign                 // /=
	RemAssign                 // %=
	AndAssign                 // &=
	OrAssign                  // |=
	XorAssign                 // ^=
	ShlAssign                 // <<=
	ShrAssign                 // >>=
)

var assignOpText = [...]string{
	Assign: "=", AddAssign: "+=", SubAssign: "-=", MulAssign: "*=", QuoAssign: "/=",
	RemAssign: "%=", AndAssign: "&=", OrAssign: "|=", XorAssign: "^=",
	ShlAssign: "<<=", ShrAssign: ">>=",
}

func (o AssignOp) String() string {
	if int(o) < len(assignOpText) {
		return assignOpText[o]
	}
	return fmt.Sprintf("AssignOp(%d)", uint8(o))
}

// BinOp returns the binary operator a compound assignment applies, and ok=false
// for plain Assign. Elaboration rewrites `lv op= v` to `lv = lv op v`, and this
// is the correspondence it rewrites through.
func (o AssignOp) BinOp() (BinOp, bool) {
	switch o {
	case AddAssign:
		return Add, true
	case SubAssign:
		return Sub, true
	case MulAssign:
		return Mul, true
	case QuoAssign:
		return Quo, true
	case RemAssign:
		return Rem, true
	case AndAssign:
		return BitAnd, true
	case OrAssign:
		return BitOr, true
	case XorAssign:
		return BitXor, true
	case ShlAssign:
		return Shl, true
	case ShrAssign:
		return Shr, true
	default:
		return 0, false
	}
}

// LitKind is the kind of a literal (SURFACE_IR.md §2.4). The value is pending:
// a Literal carries the lexeme, and decoding happens in elaboration.
type LitKind uint8

const (
	LitInt LitKind = iota
	LitFloat
	LitString
	LitByte
	LitBool
	LitUnit
)

var litKindText = [...]string{
	LitInt: "int", LitFloat: "float", LitString: "str",
	LitByte: "byte", LitBool: "bool", LitUnit: "unit",
}

func (k LitKind) String() string {
	if int(k) < len(litKindText) {
		return litKindText[k]
	}
	return fmt.Sprintf("LitKind(%d)", uint8(k))
}

// Assoc is the associativity of a binary operator (SYNTAX.md §8).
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

// Precedence ladder (SYNTAX.md §8), highest binds tightest. Binary levels run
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

// BinOpInfo returns the precedence and associativity of o. It is total: every
// binary operator has a level in the ladder.
func BinOpInfo(o BinOp) OpInfo {
	switch o {
	case Dollar:
		return OpInfo{PrecDollar, AssocRight}
	case PipeOp:
		return OpInfo{PrecPipe, AssocLeft}
	case Or:
		return OpInfo{PrecOr, AssocLeft}
	case And:
		return OpInfo{PrecAnd, AssocLeft}
	case Eq, Ne, Lt, Gt, Le, Ge:
		return OpInfo{PrecCompare, AssocNone}
	case BitOr:
		return OpInfo{PrecBitOr, AssocLeft}
	case BitXor:
		return OpInfo{PrecBitXor, AssocLeft}
	case BitAnd:
		return OpInfo{PrecBitAnd, AssocLeft}
	case Shl, Shr:
		return OpInfo{PrecShift, AssocLeft}
	case Add, Sub:
		return OpInfo{PrecAdd, AssocLeft}
	default: // Mul, Quo, Rem
		return OpInfo{PrecMul, AssocLeft}
	}
}

// UnOpInfo returns the precedence of a prefix operator (SYNTAX.md §8 level 3).
func UnOpInfo(UnOp) OpInfo { return OpInfo{PrecPrefix, AssocNone} }
