// Package types is core's type language: the solved types of CORE_IR.md §2. It
// depends on no phase of the compiler and holds no mutable state, so a core type
// is a finished value.
//
// The delta from the checker's type language (typing/types) is §2.2: there is no
// unification variable (§2.2.1), so a core node cannot hold a pointer into solver
// state; no scheme (§2.2.3), since quantification is a declaration form; and a Var
// is identified by name rather than by pointer (§2.2.4), which is what makes Equal
// structural. Everything else is identical in both languages.
package types

import (
	"fmt"
	"strings"
)

// Type is a solved rei type. The interface is sealed: Con, Var, Fn, Ref and Tuple
// are the complete inventory of CORE_IR.md §2, so a type switch over it is total.
type Type interface {
	isType()
	String() string
}

// Con is a type constructor application: a base type (Int, Bool, …) with no
// arguments, a builtin (Slice<T>, Map<K,V>), or a declared record/ADT D<τ̄>.
type Con struct {
	Name string
	Args []Type
}

func (*Con) isType() {}

// Var is a type variable bound by the enclosing declaration's type parameters
// (Ξ in CORE_IR.md §3.2). Unlike the checker's rigid variable it has no identity
// beyond its Name (§2.2.4): two Vars are equal iff their names are.
type Var struct {
	Name string
}

func (*Var) isType() {}

// Fn is a function type fn(τ̄) -> τ_r.
type Fn struct {
	Params []Type
	Result Type
}

func (*Fn) isType() {}

// Ref is a reference type &τ or &mut τ. Core retains the distinction (§2.2.2):
// KS-Assign and K-Unary are stated over it, and CODEGEN.md §3 erases it.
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

// Base type singletons (TYPING.md §2). They are shared immutable values, and
// zonking interns every nullary base Con to the singleton of that name, so a
// base type is one allocation per program rather than one per occurrence.
var (
	Int     = &Con{Name: "Int"}
	Int8    = &Con{Name: "Int8"}
	Int16   = &Con{Name: "Int16"}
	Int32   = &Con{Name: "Int32"}
	Int64   = &Con{Name: "Int64"}
	Uint    = &Con{Name: "Uint"}
	Uint8   = &Con{Name: "Uint8"}
	Uint16  = &Con{Name: "Uint16"}
	Uint32  = &Con{Name: "Uint32"}
	Uint64  = &Con{Name: "Uint64"}
	Float   = &Con{Name: "Float"}
	Float32 = &Con{Name: "Float32"}
	String  = &Con{Name: "String"}
	Bool    = &Con{Name: "Bool"}
	Byte    = &Con{Name: "Byte"}
	Unit    = &Con{Name: "Unit"}
	// Dynamic is the opaque type of a Go `any`/`interface{}` value (FFI.md).
	Dynamic = &Con{Name: "Dynamic"}
)

var baseNames = map[string]*Con{
	"Int": Int, "Int8": Int8, "Int16": Int16, "Int32": Int32, "Int64": Int64,
	"Uint": Uint, "Uint8": Uint8, "Uint16": Uint16, "Uint32": Uint32, "Uint64": Uint64,
	"Float": Float, "Float32": Float32,
	"String": String, "Bool": Bool, "Byte": Byte, "Unit": Unit, "Dynamic": Dynamic,
}

// LookupBase returns the base-type singleton for a name, if any.
func LookupBase(name string) (*Con, bool) {
	c, ok := baseNames[name]
	return c, ok
}

// IsUnit reports whether t is the Unit type.
func IsUnit(t Type) bool {
	c, ok := t.(*Con)
	return ok && c.Name == "Unit"
}

// IsIntegral reports whether t is one of the integer base types (including Byte).
func IsIntegral(t Type) bool {
	c, ok := t.(*Con)
	if !ok || len(c.Args) != 0 {
		return false
	}
	switch c.Name {
	case "Int", "Int8", "Int16", "Int32", "Int64",
		"Uint", "Uint8", "Uint16", "Uint32", "Uint64", "Byte":
		return true
	}
	return false
}

// IsFloating reports whether t is one of the floating-point base types.
func IsFloating(t Type) bool {
	c, ok := t.(*Con)
	return ok && len(c.Args) == 0 && (c.Name == "Float" || c.Name == "Float32")
}

// Equal decides type equality, which for core is structural equality
// (CORE_IR.md §2.2.4). It needs no solver state and mutates nothing: the checker's
// Equal has to force unification variables and compare Vars by identity, and
// neither concern survives into this language.
func Equal(a, b Type) bool {
	switch a := a.(type) {
	case *Con:
		b, ok := b.(*Con)
		if !ok || a.Name != b.Name || len(a.Args) != len(b.Args) {
			return false
		}
		return allEqual(a.Args, b.Args)
	case *Var:
		b, ok := b.(*Var)
		return ok && a.Name == b.Name
	case *Fn:
		b, ok := b.(*Fn)
		if !ok || len(a.Params) != len(b.Params) {
			return false
		}
		return allEqual(a.Params, b.Params) && Equal(a.Result, b.Result)
	case *Ref:
		b, ok := b.(*Ref)
		return ok && a.Mut == b.Mut && Equal(a.Elem, b.Elem)
	case *Tuple:
		b, ok := b.(*Tuple)
		return ok && len(a.Elems) == len(b.Elems) && allEqual(a.Elems, b.Elems)
	default:
		return a == nil && b == nil
	}
}

func allEqual(as, bs []Type) bool {
	for i := range as {
		if !Equal(as[i], bs[i]) {
			return false
		}
	}
	return true
}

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
