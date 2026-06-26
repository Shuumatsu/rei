package codegen

import (
	goast "go/ast"
	gotoken "go/token"
	"strconv"

	"rei.dev/shared/token"
)

// Low-level go/ast construction helpers. The code generator builds a real Go
// syntax tree and prints it with go/format (see codegen.go); these helpers keep
// the emitters readable. go/printer adds exactly the parentheses an expression
// tree requires, so the emitters build the natural tree and never parenthesize.

// ident builds a Go identifier node. It is also used to splice a small amount of
// verbatim Go text into the tree (e.g. the Unit type's `struct{}`), since
// go/printer emits an *ast.Ident's name verbatim.
func ident(name string) *goast.Ident { return goast.NewIdent(name) }

// sel builds the selector expression x.name.
func sel(x goast.Expr, name string) *goast.SelectorExpr {
	return &goast.SelectorExpr{X: x, Sel: ident(name)}
}

// qualified builds a package-qualified reference pkg.name.
func qualified(pkg, name string) *goast.SelectorExpr { return sel(ident(pkg), name) }

// call builds the application fn(args...).
func call(fn goast.Expr, args ...goast.Expr) *goast.CallExpr {
	return &goast.CallExpr{Fun: fn, Args: args}
}

// instantiate applies type arguments to a generic base, choosing the go/ast
// shape Go requires: bare for none, IndexExpr for one, IndexListExpr for many.
func instantiate(base goast.Expr, args []goast.Expr) goast.Expr {
	switch len(args) {
	case 0:
		return base
	case 1:
		return &goast.IndexExpr{X: base, Index: args[0]}
	default:
		return &goast.IndexListExpr{X: base, Indices: args}
	}
}

// strLit builds a double-quoted Go string literal from a raw (unquoted) string.
func strLit(s string) *goast.BasicLit {
	return &goast.BasicLit{Kind: gotoken.STRING, Value: strconv.Quote(s)}
}

// unitType is the Go type the rei Unit type maps to: struct{}. It is spliced as
// verbatim text so it prints compactly; a synthetic empty StructType node prints
// as the multi-line `struct {\n}`, which we only want for empty record/variant
// struct *declarations*.
func unitType() goast.Expr { return ident("struct{}") }

// unitLit is the rei Unit value (): the Go expression struct{}{}.
func unitLit() goast.Expr { return &goast.CompositeLit{Type: unitType()} }

// field builds a single named field `name type`.
func field(name string, typ goast.Expr) *goast.Field {
	return &goast.Field{Names: []*goast.Ident{ident(name)}, Type: typ}
}

// results wraps a single result type in a FieldList (a one-result signature).
func results(typ goast.Expr) *goast.FieldList {
	return &goast.FieldList{List: []*goast.Field{{Type: typ}}}
}

// define builds `lhs := rhs`.
func define(lhs, rhs goast.Expr) *goast.AssignStmt {
	return &goast.AssignStmt{Lhs: []goast.Expr{lhs}, Tok: gotoken.DEFINE, Rhs: []goast.Expr{rhs}}
}

// blank builds `_ = rhs`, used to satisfy Go's unused-variable rule.
func blank(rhs goast.Expr) *goast.AssignStmt {
	return &goast.AssignStmt{Lhs: []goast.Expr{ident("_")}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{rhs}}
}

// ret builds `return x`.
func ret(x goast.Expr) *goast.ReturnStmt { return &goast.ReturnStmt{Results: []goast.Expr{x}} }

// binaryToks maps rei infix operators to their Go token.
var binaryToks = map[token.Kind]gotoken.Token{
	token.PLUS: gotoken.ADD, token.MINUS: gotoken.SUB, token.STAR: gotoken.MUL,
	token.SLASH: gotoken.QUO, token.PERCENT: gotoken.REM,
	token.EQ: gotoken.EQL, token.NEQ: gotoken.NEQ,
	token.LT: gotoken.LSS, token.GT: gotoken.GTR, token.LE: gotoken.LEQ, token.GE: gotoken.GEQ,
	token.ANDAND: gotoken.LAND, token.OROR: gotoken.LOR,
	token.AMP: gotoken.AND, token.PIPE: gotoken.OR, token.CARET: gotoken.XOR,
	token.SHL: gotoken.SHL, token.SHR: gotoken.SHR,
}

// unaryToks maps rei prefix operators (other than deref, which is a StarExpr) to
// their Go token.
var unaryToks = map[token.Kind]gotoken.Token{
	token.MINUS: gotoken.SUB, token.BANG: gotoken.NOT, token.AMP: gotoken.AND,
}

// assignToks maps rei assignment operators to their Go token.
var assignToks = map[token.Kind]gotoken.Token{
	token.ASSIGN: gotoken.ASSIGN,
	token.PLUSEQ: gotoken.ADD_ASSIGN, token.MINUSEQ: gotoken.SUB_ASSIGN,
	token.STAREQ: gotoken.MUL_ASSIGN, token.SLASHEQ: gotoken.QUO_ASSIGN,
	token.PERCENTEQ: gotoken.REM_ASSIGN, token.AMPEQ: gotoken.AND_ASSIGN,
	token.PIPEEQ: gotoken.OR_ASSIGN, token.CARETEQ: gotoken.XOR_ASSIGN,
	token.SHLEQ: gotoken.SHL_ASSIGN, token.SHREQ: gotoken.SHR_ASSIGN,
}

// binaryExpr builds a Go binary operation from a rei operator kind.
func binaryExpr(op token.Kind, x, y goast.Expr) goast.Expr {
	return &goast.BinaryExpr{X: binaryOperand(x), Op: binaryToks[op], Y: binaryOperand(y)}
}

// binaryOperand parenthesizes composite literals in binary expressions. Go's
// grammar otherwise parses `if x == T{} {` ambiguously as the start of the `if`
// block; `(T{})` is the valid expression operand.
func binaryOperand(x goast.Expr) goast.Expr {
	if _, ok := x.(*goast.CompositeLit); ok {
		return &goast.ParenExpr{X: x}
	}
	return x
}

// unaryExpr builds a Go prefix operation from a rei unary operator kind.
// Dereference (`*x`) is a StarExpr in expression position, not a UnaryExpr.
func unaryExpr(op token.Kind, x goast.Expr) goast.Expr {
	if op == token.STAR {
		return &goast.StarExpr{X: x}
	}
	tok, ok := unaryToks[op]
	if !ok {
		tok = gotoken.SUB
	}
	return &goast.UnaryExpr{Op: tok, X: x}
}

// rawExpr splices verbatim Go text as an expression node. It is used only for
// internal-error placeholders (which intentionally yield unparseable output that
// surfaces as a "generated Go did not parse" error).
func rawExpr(text string) goast.Expr { return goast.NewIdent(text) }

// rawStmt splices verbatim Go text (typically a comment) as a statement node.
func rawStmt(text string) goast.Stmt { return &goast.ExprStmt{X: goast.NewIdent(text)} }
