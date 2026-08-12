package core

import "rei.dev/compiler/typing/types"

// Expr is a typed core expression. Every node embeds Typed (so Ty() is answered
// uniformly) and marks itself with isExpr(). The sugar nodes of the surface tree
// (Pipe, Paren, Ascription, if-let, UnsafeExpr, the `$` binary) have no core
// counterpart — they are removed by elaborate, not represented here.
type Expr interface {
	Ty() types.Type
	isExpr()
}

// Var is a resolved value reference (STATICS.md §7, S-Var). TyArgs are the
// explicit instantiation type arguments when a generic function is used as a
// value (empty otherwise).
type Var struct {
	Typed
	Sym    Symbol
	TyArgs []types.Type
}

// Lit is a scalar literal. Text is the raw lexeme (decoded by translate).
type Lit struct {
	Typed
	Kind LitKind
	Text string
}

// Tuple is `(e1, …, en)` (n ≥ 2).
type Tuple struct {
	Typed
	Elems []Expr
}

// SliceLit is a Slice literal `[e1, …, ..tail?]`; Tail is nil when there is no
// spread.
type SliceLit struct {
	Typed
	Elems []Expr
	Tail  Expr
}

// Slice is a range sub-slice `recv[lo..hi]` / `recv[lo..=hi]` on the Slice
// builtin; Lo/Hi are nil when the bound is omitted. It lowers to a Go reslice.
type Slice struct {
	Typed
	Recv      Expr
	Lo        Expr
	Hi        Expr
	Inclusive bool
}

// Unary is a prefix operator application. For Ref, the &mut vs & distinction is
// already checked and erased (both are Ref).
type Unary struct {
	Typed
	Op UnOp
	X  Expr
}

// Binary is an infix operator that Go supports natively on the operand type.
type Binary struct {
	Typed
	Op BinOp
	L  Expr
	R  Expr
}

// App is a call of a function value or a top-level/static function. TyArgs are
// the instantiation type arguments in scheme-variable order; a residual unsolved
// Meta in TyArgs is permitted (translate drops it and lets Go infer).
type App struct {
	Typed
	Fn     Expr
	Args   []Expr
	TyArgs []types.Type
}

// Dispatch is a method call `recv.method(args)`. It covers both concrete-receiver
// (static) and interface-receiver (dynamic) dispatch — Go emits `recv.Method(…)`
// for both. UFCS free-call form `method(recv, args)` also elaborates to Dispatch.
// TyArgs carries the method's instantiation type arguments.
type Dispatch struct {
	Typed
	Recv   Expr
	Method string
	Args   []Expr
	TyArgs []types.Type
}

// Index is `recv[i]`.
type Index struct {
	Typed
	Recv  Expr
	Index Expr
}

// Select is value projection `recv.name` (records and foreign structs). The
// surface `::` path flag is resolved away — a path member is a Var/Dispatch.
type Select struct {
	Typed
	Recv Expr
	Name string
}

// TupleField is positional tuple projection `recv.0`.
type TupleField struct {
	Typed
	Recv  Expr
	Index int
}

// Lam is a closure; both surface forms (bare-expression and block-with-result)
// unify here, with Body an Expr (a Block when there is more than one statement).
type Lam struct {
	Typed
	Params []Param
	Body   Expr
}

// Match is `match scrutinee { arms }`.
type Match struct {
	Typed
	Scrutinee Expr
	Arms      []MatchArm
}

// MatchArm is one arm `pat (if guard)? -> body`; Guard is nil when absent.
type MatchArm struct {
	Pat   Pattern
	Guard Expr
	Body  Expr
}

// If is `if cond then else` (the condition form; if-let is desugared to Match).
type If struct {
	Typed
	Cond Expr
	Then Expr
	Else Expr
}

// Con is a constructor application; Args are in declared field order (record-form
// construction is normalized to positional).
type Con struct {
	Typed
	Con  ConRef
	Args []Expr
}

// Record is a record literal; the record type is the node's Ty. Fields are in
// declared order.
type Record struct {
	Typed
	Fields []FieldInit
}

// RecordUpd is `{ ..base, f: e, … }`.
type RecordUpd struct {
	Typed
	Base   Expr
	Fields []FieldInit
}

// Downcast is `as<T>(x)`: the checked recovery of a concrete type from a Dynamic
// value, yielding Option<T> (DYNAMICS.md §6). Target is the recovered type.
type Downcast struct {
	Typed
	Target types.Type
	X      Expr
}

// Coerce makes an implicit conversion explicit (DYNAMICS.md §6): Dynamic boxing,
// FFI nil-wrapping, or interface widening. The node's Ty is the target (To is
// kept for clarity/lint); X carries the pre-coercion value.
type Coerce struct {
	Typed
	X  Expr
	To types.Type
}

// ForeignCall is a call into an imported Go package (DYNAMICS.md §6): the raw Go
// call `Sel.GoName(Args)` marshaled into the node's rei result type (nil-safety
// wrapping of pointers/errors, tuple packing of multi-returns). Path is the Go
// import path to add; Variadic passes trailing args straight into a Go variadic.
type ForeignCall struct {
	Typed
	Path     string
	Sel      string
	GoName   string
	Args     []Expr
	Variadic bool
}

// Block is a block used as a value: run Stmts for effect, then yield Result
// (Unit when Result is nil). It is the body form for Lam/If/Match and the whole
// function body.
type Block struct {
	Typed
	Stmts  []Stmt
	Result Expr
}

func (*Var) isExpr()         {}
func (*Lit) isExpr()         {}
func (*Tuple) isExpr()       {}
func (*SliceLit) isExpr()    {}
func (*Slice) isExpr()       {}
func (*Unary) isExpr()       {}
func (*Binary) isExpr()      {}
func (*App) isExpr()         {}
func (*Dispatch) isExpr()    {}
func (*Index) isExpr()       {}
func (*Select) isExpr()      {}
func (*TupleField) isExpr()  {}
func (*Lam) isExpr()         {}
func (*Match) isExpr()       {}
func (*If) isExpr()          {}
func (*Con) isExpr()         {}
func (*Record) isExpr()      {}
func (*RecordUpd) isExpr()   {}
func (*Downcast) isExpr()    {}
func (*Coerce) isExpr()      {}
func (*ForeignCall) isExpr() {}
func (*Block) isExpr()       {}
