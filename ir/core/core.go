// Package core is the reified typed intermediate representation of rei, specified
// normatively by docs/spec/CORE_IR.md; remaining deviations are recorded in
// docs/compiler/IR.md §6. It is the second of the two representations a program
// passes through:
//
//	surface ──elaborate──▶ core (typed) ──translate──▶ target
//
// Unlike the surface IR, core carries no source spans and no sugar: every
// pipe/$/use/if-let/ascription is already desugared, every name is resolved to
// a Symbol, every constructor to a ConRef, and every expression and pattern
// carries its solved type. Every such fact is structure rather than a side table
// keyed by node identity. Diagnostics are emitted against surface spans, so core
// deliberately holds no positions.
//
// Node representation follows the surface IR convention: each node kind is its
// own struct implementing a sealed interface (Expr/Stmt/Pattern/Decl/TypeBody).
// Every Expr and Pattern embeds Typed and so answers Ty(); the invariant "every
// node is fully typed and resolved" is decided by Lint (CORE_IR.md §3, §4.3).
package core

import "rei.dev/types"

// Typed is embedded in every Expr and Pattern. It holds the node's solved type
// and provides the Ty() accessor the Expr/Pattern interfaces require. It is a
// plain exported field so elaborate (a different package) can build nodes with
// struct literals while the interface still exposes only Ty().
type Typed struct {
	T types.Type
}

// Ty returns the node's solved type.
func (t Typed) Ty() types.Type { return t.T }

// SymbolKind classifies how a resolved value name binds (TYPING.md §7, S-Var).
// SymUnknown is the zero value and is never valid in lint-clean core.
type SymbolKind uint8

const (
	SymUnknown  SymbolKind = iota
	SymLocal               // a local introduced by let/match
	SymParam               // a function/method/closure parameter
	SymTopFn               // a top-level function (Σ)
	SymCtor                // a nullary constructor used as a value
	SymBuiltin             // a built-in value
	SymCrossPkg            // a function imported from another rei package
	SymForeign
)

// Symbol is a resolved value name. For a local or same-package name Module is "" and Stem
// is the defining file stem (CORE_IR.md §1.1) — which file of the package declares it. For
// a SymCrossPkg reference Module is the import path and Stem the selector it is imported
// under. Either way these are facts about the program; the policy that turns them into a
// target identifier is MODULES.md §9, and lives in the consumer.
type Symbol struct {
	Module string
	Name   string
	Stem   string
	Kind   SymbolKind
}

// ConRef is a resolved constructor: the owning type and variant. Module is the
// import selector for a constructor from another rei module ("" when local).
type ConRef struct {
	Module  string
	Ty      string
	Variant string
}

// String names the constructor as a diagnostic refers to it, qualified by the owning
// module when it has one.
func (c ConRef) String() string {
	if c.Module != "" {
		return c.Module + "." + c.Ty + "." + c.Variant
	}
	return c.Ty + "." + c.Variant
}

// LitKind is the kind of a literal (mirrors the base types of TYPING.md §2).
type LitKind uint8

const (
	LitInt LitKind = iota
	LitFloat
	LitString
	LitByte
	LitBool
	LitUnit
)

// Value is a literal's decoded value ν (CORE_IR.md §1.7): core holds no source
// text, so escapes, raw strings, radix prefixes and digit separators are already
// discharged. Kind selects the one field that carries the value:
//
//	LitInt, LitByte    Int
//	LitFloat           Float
//	LitString          Str
//	LitBool            Bool
//	LitUnit            none
//
// Int is unsigned because a rei integer literal is — negation is a unary node over
// it, never part of it — so one field spans every width including Uint64.
type Value struct {
	Kind  LitKind
	Int   uint64
	Float float64
	Str   string
	Bool  bool
}

// Constructors per kind, so no caller can pair a Kind with the wrong field.
func IntValue(v uint64) Value    { return Value{Kind: LitInt, Int: v} }
func FloatValue(v float64) Value { return Value{Kind: LitFloat, Float: v} }
func StringValue(s string) Value { return Value{Kind: LitString, Str: s} }
func ByteValue(b byte) Value     { return Value{Kind: LitByte, Int: uint64(b)} }
func BoolValue(b bool) Value     { return Value{Kind: LitBool, Bool: b} }
func UnitValue() Value           { return Value{Kind: LitUnit} }

// BinOp is a binary operator that Go supports natively on the operand type.
// Operators that require a capability method (derived Eq/Ord on composite types)
// are not BinOps — elaborate lowers those to an App/Dispatch to the method.
type BinOp uint8

const (
	Add BinOp = iota
	Sub
	Mul
	Quo
	Rem
	Eq
	Ne
	Lt
	Le
	Gt
	Ge
	And // &&
	Or  // ||
	BitAnd
	BitOr
	BitXor
	Shl
	Shr
)

// UnOp is a prefix operator. Ref covers both & and &mut (the read/write
// distinction is checked in elaborate and erased in Go); Deref is *.
type UnOp uint8

const (
	Neg   UnOp = iota // -
	Not               // !
	Deref             // *
	Ref               // & / &mut
)

// Receiver classifies a method's self parameter (mirrors surface.Receiver, minus the
// not-a-method case which does not occur on a core Method).
type Receiver uint8

const (
	RecvValue  Receiver = iota // self
	RecvRef                    // &self
	RecvRefMut                 // &mut self
)

// ExportLevel is a declaration's visibility tier χ (CORE_IR.md §1.1, MODULES.md
// §6): FilePrivate is visible in its own file, Internal across the package, and
// External to importers. What each tier lowers to is MODULES.md §9.
type ExportLevel uint8

const (
	FilePrivate ExportLevel = iota
	Internal
	External
)

// TypeParam is a resolved type parameter with its capability/interface bounds
// (the surface `where` clause). A bound is a Con: a built-in capability (no
// args) or a possibly-generic interface.
type TypeParam struct {
	Name   string
	Bounds []*types.Con
}

// Param is a function/method/closure parameter carrying its resolved type.
type Param struct {
	Name string
	Ty   types.Type
}

// Field is a resolved record or variant field.
type Field struct {
	Name string
	Ty   types.Type
}

type FieldUnopt uint8

const (
	UnoptNone FieldUnopt = iota
	UnoptPtr
	UnoptPtrSlice
	UnoptVal
)

type FieldInit struct {
	Name   string
	GoName string
	Value  Expr
	Unopt  FieldUnopt
}

// FieldPat is one field of a record/record-variant pattern; Pat is nil for the
// punning shorthand `{ name }` which binds Name.
type FieldPat struct {
	Name string
	Pat  Pattern
}
