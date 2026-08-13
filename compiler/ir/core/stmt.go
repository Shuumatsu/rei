package core

// Stmt is a statement inside a Block. The surface `use` statement has no core
// counterpart — it is desugared to a call whose last argument is a Lam. A bare
// block used for effect is an ExprStmt wrapping a Block.
type Stmt interface {
	isStmt()
}

// Let binds a pattern to a value; the optional type annotation is consumed into the
// Init's type. Mut is the binding's mutability tier, which mut(lv) needs to decide an
// Assign (CORE_IR.md §1.3, §3.4). Mut is only ever set for a single BindPat.
type Let struct {
	Mut  bool
	Pat  Pattern
	Init Expr
}

// Assign is `lvalue = value`. Compound assignments (`+=` etc.) are desugared to
// a plain assignment of the corresponding Binary in elaborate.
type Assign struct {
	LValue Expr
	Value  Expr
}

// ExprStmt is an expression evaluated for effect.
type ExprStmt struct {
	X Expr
}

func (*Let) isStmt()      {}
func (*Assign) isStmt()   {}
func (*ExprStmt) isStmt() {}
