package core

import "rei.dev/compiler/ir/types"

// Pattern is a typed core pattern. Like Expr, every pattern embeds Typed and is
// fully resolved: a ConPat carries its ConRef and its sub-patterns in declared
// field order (record-form is normalized to positional), and field puns are
// expanded.
type Pattern interface {
	Ty() types.Type
	isPattern()
}

// WildcardPat is `_`.
type WildcardPat struct {
	Typed
}

// LitPat matches a literal, carrying its decoded value (CORE_IR.md §1.4).
type LitPat struct {
	Typed
	Value
}

// BindPat binds a name.
type BindPat struct {
	Typed
	Name string
}

// ConPat is a constructor pattern; Args are the sub-patterns in declared field
// order.
type ConPat struct {
	Typed
	Con  ConRef
	Args []Pattern
}

// RecordPat destructures a record by field name.
type RecordPat struct {
	Typed
	Fields []FieldPat
}

// TuplePat is `(p1, …, pn)`.
type TuplePat struct {
	Typed
	Elems []Pattern
}

// SlicePat is `[p1, …, ..rest]`; Rest is nil when there is no trailing `..`,
// otherwise it points at the bound name ("" for an anonymous `..`).
type SlicePat struct {
	Typed
	Elems []Pattern
	Rest  *string
}

// OrPat is `p1 | p2 | …`.
type OrPat struct {
	Typed
	Alts []Pattern
}

// AsPat is `name @ pat`.
type AsPat struct {
	Typed
	Name string
	Pat  Pattern
}

func (*WildcardPat) isPattern() {}
func (*LitPat) isPattern()      {}
func (*BindPat) isPattern()     {}
func (*ConPat) isPattern()      {}
func (*RecordPat) isPattern()   {}
func (*TuplePat) isPattern()    {}
func (*SlicePat) isPattern()    {}
func (*OrPat) isPattern()       {}
func (*AsPat) isPattern()       {}
