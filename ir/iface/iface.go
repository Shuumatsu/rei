// Package iface is a compiled rei module's public interface: the separate-compilation
// protocol of MODULES.md §8, and the model the `.d.rei` codec (drei.go) encodes.
//
// It is a protocol package over ir/core/types, so an interface is a finished value: no
// unification variable, and a type parameter identified by name rather than by
// pointer. That is what lets the driver and the language server orchestrate a build
// against a dependency's interface without importing the type checker, and what
// removes the variable re-interning a pointer-identity model forces on every decode.
//
// The checker converts in both directions at its own boundary: it produces a Module
// from a checked package, and consumes one when surfacing an import.
package iface

import "rei.dev/types"

// Module is the complete `pub` surface of a compiled rei module together with the Go
// binding the driver assigns it. It is the single canonical model: produced once,
// consumed once, and identical whether the dependency is an in-process sibling or an
// external library reconstructed from its `.d.rei`.
type Module struct {
	GoImportPath string // e.g. "reimain/mathx"
	GoPkgName    string // e.g. "mathx" (the Go selector); a sibling file's stem when SamePackage
	SamePackage  bool   // an in-package sibling file: codegen emits a same-package ref, no import (MODULES.md §4)
	Funcs        map[string]*Scheme
	ADTs         map[string]*ADT
	Records      map[string]*Record
	Interfaces   map[string]*Interface
	Methods      map[string]map[string]*Method // exported type -> its method set
	Aliases      map[string]*Alias
	Deps         []string // Go import paths of the rei modules this one depends on
}

// New allocates a Module with every map initialized, so a producer and the decoder
// start from the same empty shape.
func New() *Module {
	return &Module{
		Funcs:      map[string]*Scheme{},
		ADTs:       map[string]*ADT{},
		Records:    map[string]*Record{},
		Interfaces: map[string]*Interface{},
		Methods:    map[string]map[string]*Method{},
		Aliases:    map[string]*Alias{},
	}
}

// Param is one quantified type parameter with its declared bounds — a built-in
// capability (no arguments) or a possibly-generic interface. Name and bounds travel
// together, so there is no parallel array to keep aligned by index.
type Param struct {
	Name   string
	Bounds []*types.Con
}

// Scheme is an exported function's signature ∀ā. Q ⇒ τ.
type Scheme struct {
	Params []Param
	Type   types.Type
}

// ADT is an exported sum type: its parameters, its derived capabilities, and its
// ordered variants.
type ADT struct {
	Name     string
	Params   []Param
	Derives  map[string]bool // capabilities granted by `derive(…)`
	Variants []Variant
}

// Variant is one constructor: its field types in positional order, their labels when
// declared in record form, and which form that was.
type Variant struct {
	Name       string
	Fields     []types.Type
	FieldNames []string // aligned with Fields; "" for a positional field
	IsRecord   bool
}

// Variant finds a constructor by name.
func (a *ADT) Variant(name string) (Variant, bool) {
	for _, v := range a.Variants {
		if v.Name == name {
			return v, true
		}
	}
	return Variant{}, false
}

// Record is an exported record type: its parameters, derived capabilities, and
// ordered fields.
type Record struct {
	Name    string
	Params  []Param
	Derives map[string]bool
	Fields  []Field
}

// Field is one declared record field.
type Field struct {
	Name string
	Type types.Type
}

// Interface is an exported interface: its parameters, the interfaces it embeds, and
// its own method signatures.
type Interface struct {
	Name    string
	Params  []Param
	Embeds  []*types.Con
	Methods []*Method
}

// Method is a method signature. A method's own type parameters (those beyond the
// owner's, making it a generic method) are not part of the exported surface: the
// interface transports the signature a caller checks against, and an importer
// instantiates any variable it does not recognize as the owner's.
type Method struct {
	Name   string
	Recv   Receiver
	Params []types.Type
	Result types.Type
}

// Alias is an exported `pub using` alias: `Name<ā>` instantiates Target by
// substituting the parameters with ā.
type Alias struct {
	Params []Param
	Target types.Type
}

// Receiver classifies a method's self parameter. Unlike core's, this enum includes
// RecvNone: an associated function `Owner::fn` is part of the exported surface and
// has no receiver.
type Receiver uint8

const (
	RecvNone Receiver = iota
	RecvValue
	RecvRef
	RecvRefMut
)

// LocalTypeNames is the set of a module's own exported type names. References to
// them inside its schemes and definitions are bare, and an importer qualifies them
// with the module's Go selector.
func (m *Module) LocalTypeNames() map[string]bool {
	s := map[string]bool{}
	for tn := range m.ADTs {
		s[tn] = true
	}
	for tn := range m.Records {
		s[tn] = true
	}
	for tn := range m.Interfaces {
		s[tn] = true
	}
	return s
}

// ParamNames is the parameter list's names, in order.
func ParamNames(ps []Param) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

// CodegenType and CodegenVariant are the codegen-facing view of one exported
// declared type: the variant structure needed to construct and match it, and the
// derived capabilities that affect expression lowering.
type CodegenType struct {
	Name        string
	IsSum       bool
	IsInterface bool
	Derives     map[string]bool
	Variants    []CodegenVariant
}

// CodegenVariant is one variant's codegen view.
type CodegenVariant struct {
	Name       string
	FieldNames []string
	IsRecord   bool
}

// CodegenTypes returns the codegen view of this module's exported declared types, in
// name order per kind. Records carry no variant structure, but their derived
// capabilities still affect lowering.
func (m *Module) CodegenTypes() []CodegenType {
	out := make([]CodegenType, 0, len(m.ADTs)+len(m.Records)+len(m.Interfaces))
	for _, name := range sortedMapKeys(m.ADTs) {
		a := m.ADTs[name]
		ct := CodegenType{Name: name, IsSum: true, Derives: a.Derives}
		for _, v := range a.Variants {
			ct.Variants = append(ct.Variants, CodegenVariant{Name: v.Name, FieldNames: v.FieldNames, IsRecord: v.IsRecord})
		}
		out = append(out, ct)
	}
	for _, name := range sortedMapKeys(m.Records) {
		out = append(out, CodegenType{Name: name, Derives: m.Records[name].Derives})
	}
	for _, name := range sortedMapKeys(m.Interfaces) {
		out = append(out, CodegenType{Name: name, IsInterface: true})
	}
	return out
}
