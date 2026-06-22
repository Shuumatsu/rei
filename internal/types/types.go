// Package types is the type representation shared by the checker (internal/sema)
// and code generator (internal/codegen). It defines rei's types (STATICS.md §2),
// type schemes, capability sets, and first-order unification with an occurs check
// (STATICS.md §12). There is no generalization: schemes come only from top-level
// `fn` annotations, and locals are monomorphic.
package types

import (
	"fmt"
	"strings"
)

// Type is a rei type.
type Type interface {
	isType()
	String() string
}

// Con is a type constructor application: a base type (Int, Bool, …) with no
// arguments, a builtin (List<T>, Map<K,V>), or a declared record/ADT D<τ̄>.
type Con struct {
	Name string
	Args []Type
}

func (*Con) isType() {}

// Var is a rigid type variable, introduced by a function signature and its
// `where` clause. Two Vars are equal iff they share identity (the same *Var).
type Var struct {
	Name string
}

func (*Var) isType() {}

// Meta is a unification variable. bound is nil while unsolved; unification fills
// it in (union-find with path following via Force).
type Meta struct {
	ID    int
	bound Type
}

func (*Meta) isType() {}

// Fn is a function type fn(τ̄) -> τ_r.
type Fn struct {
	Params []Type
	Result Type
}

func (*Fn) isType() {}

// Ref is a reference type &τ or &mut τ. The read/write distinction is checked
// statically (STATICS.md §10) and erased in code generation.
type Ref struct {
	Mut  bool
	Elem Type
}

func (*Ref) isType() {}

// Tuple is an n-ary tuple type (n ≥ 2).
type Tuple struct {
	Elems []Type
}

func (*Tuple) isType() {}

// Base type singletons (STATICS.md §2). They are shared immutable values.
var (
	Int    = &Con{Name: "Int"}
	Float  = &Con{Name: "Float"}
	String = &Con{Name: "String"}
	Bool   = &Con{Name: "Bool"}
	Byte   = &Con{Name: "Byte"}
	Unit   = &Con{Name: "Unit"}
)

var baseNames = map[string]*Con{
	"Int": Int, "Float": Float, "String": String,
	"Bool": Bool, "Byte": Byte, "Unit": Unit,
}

// LookupBase returns the base-type singleton for a name, if any.
func LookupBase(name string) (*Con, bool) {
	c, ok := baseNames[name]
	return c, ok
}

// IsUnit reports whether t is the Unit type.
func IsUnit(t Type) bool {
	c, ok := Force(t).(*Con)
	return ok && c.Name == "Unit"
}

// Scheme is a (possibly polymorphic) top-level signature ∀ā. Q ⇒ τ. Vars holds
// the quantified variables and Bounds their declared capabilities (STATICS.md §2).
type Scheme struct {
	Vars   []*Var
	Bounds map[*Var][]string // capability/interface names per variable
	Type   Type
}

// Monotype builds a scheme with no quantified variables.
func Monotype(t Type) *Scheme { return &Scheme{Type: t} }

func (c *Con) String() string {
	if len(c.Args) == 0 {
		return c.Name
	}
	parts := make([]string, len(c.Args))
	for i, a := range c.Args {
		parts[i] = a.String()
	}
	return fmt.Sprintf("%s<%s>", c.Name, strings.Join(parts, ", "))
}

func (v *Var) String() string { return v.Name }

func (m *Meta) String() string {
	if m.bound != nil {
		return m.bound.String()
	}
	return fmt.Sprintf("?%d", m.ID)
}

func (f *Fn) String() string {
	parts := make([]string, len(f.Params))
	for i, p := range f.Params {
		parts[i] = p.String()
	}
	return fmt.Sprintf("fn(%s) -> %s", strings.Join(parts, ", "), f.Result.String())
}

func (r *Ref) String() string {
	if r.Mut {
		return "&mut " + r.Elem.String()
	}
	return "&" + r.Elem.String()
}

func (t *Tuple) String() string {
	parts := make([]string, len(t.Elems))
	for i, e := range t.Elems {
		parts[i] = e.String()
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
