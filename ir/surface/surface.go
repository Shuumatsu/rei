// Package surface is the surface IR of rei: the program as written, specified by
// docs/spec/SURFACE_IR.md over the grammar of docs/spec/SYNTAX.md §9.
//
// Its job is fidelity. Every sugar survives — |>, $, use, if let, ascription,
// parens, field punning, contextual .C, the :: / . distinction — because the
// language server reasons about source exactly as typed, and because elaboration
// is the one place that decides what each form means. Nodes are pure data
// carrying source spans, which is where diagnostics are quoted from.
//
// The full node set for the whole grammar lives here, so a parser and a checker
// grow against a tree that does not churn.
package surface

// Node is any AST node; every node reports the extent it covers (SURFACE_IR.md
// §2.1), as the half-open byte range [Start, End) of the source it was parsed
// from. An extent is a pair of offsets and nothing else: line and column are a
// function of an offset and the file's line index, computed where a diagnostic
// is rendered rather than carried on every node.
type Node interface {
	Span() (start, end int)
}

// extent is embedded in every node to satisfy Node.
type extent struct {
	Start int
	End   int
}

func (s extent) Span() (int, int) { return s.Start, s.End }

// NewSpanInto records the extent on a node, called by the parser once the node's
// extent is known. It is promoted to every node that embeds extent.
func (s *extent) NewSpanInto(start, end int) {
	s.Start = start
	s.End = end
}

// ---------------------------------------------------------------------------
// Module and declarations (SYNTAX.md §9.1)
// ---------------------------------------------------------------------------

// Module is a whole source file: imports followed by declarations.
type Module struct {
	extent
	Imports []*Import
	Decls   []Decl
}

// Import is `import "path" (as alias)?`.
type Import struct {
	extent
	Path  string // the raw string literal text, quotes included
	Alias string // "" if no `as` clause
}

// Decl is a top-level declaration.
type Decl interface {
	Node
	isDecl()
}

// TypeName is a possibly module-qualified type or constructor name (no args).
type TypeName struct {
	extent
	Module string // "" when unqualified
	Name   string // UpperIdent
}

// Bound is one `where` clause entry: `v: C1 + C2 + …`. Each constraint is a
// NamedType: a built-in capability (Comparable…Clone) or a possibly-generic
// interface (e.g. Iterator<a>).
type Bound struct {
	extent
	Var         string // lowerIdent type variable
	Constraints []Type
}

// Param is an annotated parameter `name: Type`.
type Param struct {
	extent
	Name string
	Type Type
}

// FnDecl is a top-level function (SYNTAX.md §9.1). Parameter and return types
// are mandatory by the grammar.
type FnDecl struct {
	extent
	Doc    string // `///` doc comment attached to this declaration (SYNTAX.md §2); "" if none
	Pub    bool
	Name   string
	Params []*Param
	Result Type
	Where  []*Bound
	Body   *Block
}

func (*FnDecl) isDecl() {}

// TypeDecl is `type Name<params> where … = body derive(…)`.
type TypeDecl struct {
	extent
	Doc     string // `///` doc comment (SYNTAX.md §2); "" if none
	Pub     bool
	Name    string
	Params  []string // type parameter names (lowerIdent)
	Where   []*Bound
	Body    TypeBody
	Derives []string // names inside derive(...)
}

func (*TypeDecl) isDecl() {}

// UsingDecl is `using Name<params> = Type`: a transparent type alias, optionally
// parameterized. Unlike a `type` declaration (which introduces a fresh nominal
// type), Name is fully interchangeable with Type — `Name<ā>` resolves to Type
// with its parameters substituted during checking, and it lowers to a Go alias
// `type Name[Ā any] = T`.
type UsingDecl struct {
	extent
	Doc    string // `///` doc comment (SYNTAX.md §2); "" if none
	Pub    bool
	Name   string
	Params []string // type parameter names (lowerIdent); nil for a monomorphic alias
	Type   Type     // RHS of a type alias `using Name<ā> = T` (Name is UpperIdent); nil for a value re-export
	Value  Expr     // RHS of a value re-export `using name = path::item` (Name is lowerIdent); nil for a type alias
}

func (*UsingDecl) isDecl() {}

// TypeBody is the right-hand side of a `type` declaration.
type TypeBody interface {
	Node
	isTypeBody()
}

// SumBody is a constructor ADT: `C1(...) | C2 | …`.
type SumBody struct {
	extent
	Variants []*Variant
}

func (*SumBody) isTypeBody() {}

// Variant is one ADT constructor. Fields is nil for a niladic variant `C`. When
// IsRecord is true the payload was written in record form `C { f: T, … }` and
// every Field carries a name; otherwise the payload is positional `C(T, …)` and
// the Fields carry types with empty names.
type Variant struct {
	extent
	Name     string // UpperIdent
	Fields   []*Field
	IsRecord bool
}

// RecordBody is `{ f1: T1, f2: T2, … }`.
type RecordBody struct {
	extent
	Fields []*Field
}

func (*RecordBody) isTypeBody() {}

// AliasBody is a type alias / newtype: `type Name = Type`.
type AliasBody struct {
	extent
	Type Type
}

func (*AliasBody) isTypeBody() {}

// Field is a record or variant field `name: Type`.
type Field struct {
	extent
	Name string
	Type Type
}

// Receiver classifies a method's `self` parameter.
type Receiver int

const (
	RecvNone   Receiver = iota // not a method (free function)
	RecvValue                  // self
	RecvRef                    // &self
	RecvRefMut                 // &mut self
)

// InterfaceDecl is `interface Name<params> { sigs }`, optionally embedding other
// interfaces after a colon: `interface Name<params>: A + B<…> { sigs }`. Embeds
// are NamedTypes naming (possibly generic) interfaces whose method sets are
// included in this one.
type InterfaceDecl struct {
	extent
	Doc     string // `///` doc comment (SYNTAX.md §2); "" if none
	Pub     bool
	Name    string
	Params  []string
	Embeds  []Type
	Methods []*MethodSig
}

func (*InterfaceDecl) isDecl() {}

// MethodSig is a method signature inside an interface.
type MethodSig struct {
	extent
	Name   string
	Recv   Receiver
	Params []*Param
	Result Type
}

// ImplDecl is `impl T { … }`: the methods defined on a type. Interface
// satisfaction is structural (a type satisfies any interface whose method set it
// covers), so there is no `impl I for T` form.
type ImplDecl struct {
	extent
	Doc     string    // `///` doc comment (SYNTAX.md §2); "" if none
	Type    *TypeName // the type the methods are defined on
	Params  []string  // impl-header type-parameter names (lowerIdent), positional: they rename the owner's parameters, e.g. `impl Box<b>` binds b to Box's first parameter (SYNTAX.md §9.1). nil for a non-generic owner
	Methods []*Method
}

func (*ImplDecl) isDecl() {}

// Method is a method definition inside an impl block. A method has no `where`
// clause of its own: it may use only its owner type's parameters and their
// declared bounds (a Go method cannot introduce type parameters or constraints).
type Method struct {
	extent
	Pub    bool
	Name   string
	Recv   Receiver
	Params []*Param
	Result Type
	Body   *Block
}

// ---------------------------------------------------------------------------
// Types (SYNTAX.md §9.2)
// ---------------------------------------------------------------------------

// Type is a type expression.
type Type interface {
	Node
	isType()
}

// NamedType is `Mod.Name<args>` — a concrete/declared type or constructor.
type NamedType struct {
	extent
	Module string // "" when unqualified
	Name   string // UpperIdent
	Args   []Type // nil when not applied
}

func (*NamedType) isType() {}

// VarType is a lowerIdent type variable.
type VarType struct {
	extent
	Name string
}

func (*VarType) isType() {}

// RefType is `&T` or `&mut T`.
type RefType struct {
	extent
	Mut  bool
	Elem Type
}

func (*RefType) isType() {}

// FnType is `fn(T,…) -> R`.
type FnType struct {
	extent
	Params []Type
	Result Type
}

func (*FnType) isType() {}

// TupleType is `(T1, T2, …)` with at least one element. A 1-tuple is written
// `(T,)` (the trailing comma distinguishes it from a parenthesized type).
type TupleType struct {
	extent
	Elems []Type
}

func (*TupleType) isType() {}

// ---------------------------------------------------------------------------
// Statements and blocks (SYNTAX.md §9.3)
// ---------------------------------------------------------------------------

// Stmt is a statement.
type Stmt interface {
	Node
	isStmt()
}

// Block is `{ stmts }`; it is also usable as an expression. Its value is the
// final expression when HasValue is true (no trailing `;`); otherwise the block
// evaluates to Unit (SYNTAX.md §9.3).
type Block struct {
	extent
	Stmts    []Stmt
	HasValue bool // final Stmt is the block's value expression (no trailing `;`)
}

func (*Block) isStmt() {}
func (*Block) isExpr() {}

// LetStmt is `let mut? pat (: T)? = e`.
type LetStmt struct {
	extent
	Mut  bool
	Pat  Pattern
	Type Type // nil when inferred
	Init Expr
}

func (*LetStmt) isStmt() {}

// UseStmt is `use p1, … <- call` (SYNTAX.md §10).
type UseStmt struct {
	extent
	Pats []Pattern
	Call Expr
}

func (*UseStmt) isStmt() {}

// AssignStmt is `lvalue op= e`; Op is ASSIGN for plain assignment.
type AssignStmt struct {
	extent
	LValue Expr
	Op     AssignOp
	Value  Expr
}

func (*AssignStmt) isStmt() {}

// ExprStmt is an expression used as a statement.
type ExprStmt struct {
	extent
	X Expr
}

func (*ExprStmt) isStmt() {}

// ---------------------------------------------------------------------------
// Patterns (SYNTAX.md §9.5)
// ---------------------------------------------------------------------------

// Pattern is a pattern.
type Pattern interface {
	Node
	isPattern()
}

// WildcardPat is `_`.
type WildcardPat struct{ extent }

func (*WildcardPat) isPattern() {}

// LitPat matches a literal.
type LitPat struct {
	extent
	Kind LitKind
	Lit  string
}

func (*LitPat) isPattern() {}

// BindPat binds a name (lowerIdent); `_name` suppresses the unused lint.
type BindPat struct {
	extent
	Name string
}

func (*BindPat) isPattern() {}

// ConPath names a constructor: qualified `T.C`, contextual `.C`, or bare `C`.
type ConPath struct {
	extent
	Type    *TypeName // nil for contextual/bare
	Name    string    // UpperIdent
	Leading bool      // true for a leading-dot `.C`
}

// ConPat is a constructor pattern `T.C(p…)` / `.C(p…)` / `C(p…)`, or the
// record-form `.C { f, f: p, … }` (then Fields is set instead of Args).
type ConPat struct {
	extent
	Con    ConPath
	Args   []Pattern   // positional sub-patterns; nil when niladic or record-form
	Fields []*FieldPat // record-form sub-patterns `.C { f, f: p }`
}

func (*ConPat) isPattern() {}

// FieldPat is one field of a record/record-variant pattern: `name: pat`, or the
// punned shorthand `name` (Pat nil) which binds `name`.
type FieldPat struct {
	extent
	Name string
	Pat  Pattern // nil for the punning shorthand `{ name }`
}

// RecordPat is `{ f, f: p, … }` — destructures a record by field name.
type RecordPat struct {
	extent
	Fields []*FieldPat
}

func (*RecordPat) isPattern() {}

// TuplePat is `(p1, p2, …)`. A 1-tuple pattern is written `(p,)`.
type TuplePat struct {
	extent
	Elems []Pattern
}

func (*TuplePat) isPattern() {}

// SlicePat is `[p1, …, ..rest]`. HasRest records a trailing `..`; Rest is the
// optional bound name ("" for an anonymous `..`).
type SlicePat struct {
	extent
	Elems   []Pattern
	HasRest bool
	Rest    string
}

func (*SlicePat) isPattern() {}

// OrPat is `p1 | p2`.
type OrPat struct {
	extent
	Alts []Pattern
}

func (*OrPat) isPattern() {}

// AsPat is `name @ pat`.
type AsPat struct {
	extent
	Name string
	Pat  Pattern
}

func (*AsPat) isPattern() {}

// ---------------------------------------------------------------------------
// Expressions (SYNTAX.md §9.4) — full set; parsing arrives across M1/M2.
// ---------------------------------------------------------------------------

// Expr is an expression.
type Expr interface {
	Node
	isExpr()
}

// Ident is a value reference / path segment (lowerIdent).
type Ident struct {
	extent
	Name string
}

func (*Ident) isExpr() {}

// Literal is an int/float/string/byte/bool/unit literal. For UnitLit Kind is
// token.LPAREN by convention with Lit "()".
type Literal struct {
	extent
	Kind LitKind
	Lit  string
}

func (*Literal) isExpr() {}

// Paren is a parenthesized expression `( e )` (grouping only).
type Paren struct {
	extent
	X Expr
}

func (*Paren) isExpr() {}

// Ascription is `(e : T)`.
type Ascription struct {
	extent
	X    Expr
	Type Type
}

func (*Ascription) isExpr() {}

// Downcast is `as<T>(e)`: the checked recovery of a concrete type from a Dynamic
// (Go `any`) value, yielding Option<T> (FFI.md).
type Downcast struct {
	extent
	Type Type
	X    Expr
}

func (*Downcast) isExpr() {}

// TupleLit is `(e1, e2, …)` with at least one element. A 1-tuple is written
// `(e,)` (the trailing comma distinguishes it from a parenthesized expression).
type TupleLit struct {
	extent
	Elems []Expr
}

func (*TupleLit) isExpr() {}

// SliceLit is `[e1, …, ..tail?]`.
type SliceLit struct {
	extent
	Elems   []Expr
	HasTail bool
	Tail    Expr // spread expression, when HasTail
}

func (*SliceLit) isExpr() {}

// Unary is a prefix operator application: -, !, * (deref), & / &mut.
type Unary struct {
	extent
	Op  UnOp
	Mut bool // for & — true when &mut
	X   Expr
}

func (*Unary) isExpr() {}

// Binary is an infix operator application (SYNTAX.md §8).
type Binary struct {
	extent
	Op    BinOp
	Left  Expr
	Right Expr
}

func (*Binary) isExpr() {}

// Pipe is `lhs |> rhs` (SYNTAX.md §8 level 13).
type Pipe struct {
	extent
	Left  Expr
	Right Expr
}

func (*Pipe) isExpr() {}

// Call is `fn(args)`.
type Call struct {
	extent
	Fn   Expr
	Args []Expr
}

func (*Call) isExpr() {}

// Index is `recv[i]`.
type Index struct {
	extent
	Recv  Expr
	Index Expr
}

func (*Index) isExpr() {}

// SliceExpr is a range slice `recv[lo..hi]` (half-open) or `recv[lo..=hi]`
// (inclusive), with either bound optional: `recv[..hi]`, `recv[lo..]`, `recv[..]`.
// Low/High are nil when omitted. Defined only for the `Slice` builtin; it lowers
// to a Go reslice `recv[lo:hi]`, which shares the backing array (an aliasing view).
type SliceExpr struct {
	extent
	Recv      Expr
	Low       Expr // nil when omitted (defaults to 0)
	High      Expr // nil when omitted (defaults to len)
	Inclusive bool // true for `..=`
}

func (*SliceExpr) isExpr() {}

// FieldAccess is member access: value projection `recv.name` (Path false) or a
// `::` path member `recv::name` (Path true — a package/file/type member). The flag
// keeps the two namespaces apart, so a value and a package of the same name never
// collide (MODULES.md §5).
type FieldAccess struct {
	extent
	Recv Expr
	Name string
	Path bool // true when written with `::`
}

func (*FieldAccess) isExpr() {}

// TupleField is `recv.0` (positional tuple projection).
type TupleField struct {
	extent
	Recv  Expr
	Index int
}

func (*TupleField) isExpr() {}

// MethodCall is a member call: a value method `recv.name(args)` (Path false) or a
// `::` path call `recv::name(args)` (Path true). See FieldAccess for the flag.
type MethodCall struct {
	extent
	Recv Expr
	Name string
	Args []Expr
	Path bool // true when written with `::`
}

func (*MethodCall) isExpr() {}

// ClosureParam is one closure parameter; Type is optional (inferred).
type ClosureParam struct {
	extent
	Pat  Pattern
	Type Type
}

// Closure is `|params| body` or `|params| -> T { block }` (SYNTAX.md §7b).
type Closure struct {
	extent
	Params []*ClosureParam
	Result Type // nil for the bare-expression form
	Body   Expr // expression body, or the Block when Result != nil
}

func (*Closure) isExpr() {}

// MatchExpr is `match e { arms }`.
type MatchExpr struct {
	extent
	Scrutinee Expr
	Arms      []*MatchArm
}

func (*MatchExpr) isExpr() {}

// MatchArm is `pat (if guard)? -> body`.
type MatchArm struct {
	extent
	Pat   Pattern
	Guard Expr // nil when absent
	Body  Expr
}

// IfExpr is `if cond { … } else { … }` or the `if let` form.
type IfExpr struct {
	extent
	// Exactly one of Cond / (LetPat,LetExpr) is set.
	Cond    Expr
	LetPat  Pattern
	LetExpr Expr
	Then    *Block
	Else    Expr // nil, *Block, or *IfExpr
}

func (*IfExpr) isExpr() {}

// UnsafeExpr is `unsafe { … }`.
type UnsafeExpr struct {
	extent
	Body *Block
}

func (*UnsafeExpr) isExpr() {}

// Constructor is a constructor expression `T.C(args)` / `.C(args)` / `C(args)`,
// or the record-form `T.C { f: e, … }` (then Fields is set instead of Args).
type Constructor struct {
	extent
	Con       ConPath
	Args      []Expr       // positional payload; nil when niladic or record-form
	Fields    []*FieldInit // record-form payload `C { f: e, … }`
	HasParens bool
}

func (*Constructor) isExpr() {}

// FieldInit is one field in a record literal/update: `name: e` or punned `name`.
type FieldInit struct {
	extent
	Name  string
	Value Expr // nil for the punning shorthand `name`
}

// RecordLit is `T { f: e, … }`.
type RecordLit struct {
	extent
	Type   TypeName
	Fields []*FieldInit
}

func (*RecordLit) isExpr() {}

// RecordUpd is `{ ..base, f: e, … }`.
type RecordUpd struct {
	extent
	Base   Expr
	Fields []*FieldInit
}

func (*RecordUpd) isExpr() {}
