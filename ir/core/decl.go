package core

import "rei.dev/ir/core/types"

// Module is one elaborated source file: its import path, its imports, and its
// declarations. A package is the concatenation of its files' Modules (there is
// no cross-file side-table to merge — same-named decls stay distinct by Stem on
// each Decl).
type Module struct {
	Path    string
	Imports []Import
	Decls   []Decl
	// Foreign carries the codegen-relevant shape of types imported from other rei
	// packages (variant structure, derives), so translate can construct/match/derive
	// over them — keyed by their Go selector-qualified name (e.g. "syntax.Shape") —
	// without the defining package's source.
	Foreign []ForeignType
}

// ForeignType is an imported rei package type as codegen needs it: its Go
// selector-qualified name, whether it is a sum type, its variants, and its derived
// capabilities.
type ForeignType struct {
	Name     string // Go selector-qualified, e.g. "syntax.Shape"
	IsSum    bool
	Derives  []string
	Variants []Variant
}

// Import is a resolved import `path (as alias)?`.
type Import struct {
	Path  string
	Alias string
}

// Decl is a top-level declaration. Every Decl carries the defining file Stem and
// its ExportLevel — which file of the package declares it, and to whom it is
// visible (CORE_IR.md §1.1). Together they are what MODULES.md §9's naming policy
// reads.
type Decl interface {
	isDecl()
	stem() string
}

// FnDecl is a top-level function. Its full signature (type params + typed params
// + result) lives on the node, replacing the typecheck.Info.FnScheme table.
type FnDecl struct {
	Stem       string
	Export     ExportLevel
	Name       string
	TypeParams []TypeParam
	Params     []Param
	Result     types.Type
	Body       *Block
}

// TypeDecl is a `type` declaration.
type TypeDecl struct {
	Stem       string
	Export     ExportLevel
	Name       string
	TypeParams []TypeParam
	Body       TypeBody
	Derives    []string
}

// InterfaceDecl is an `interface` declaration. Embeds are other interfaces whose
// method sets are included (Go interface embedding).
type InterfaceDecl struct {
	Stem       string
	Export     ExportLevel
	Name       string
	TypeParams []TypeParam
	Embeds     []types.Type
	Methods    []MethodSig
}

// ImplDecl is the set of methods defined on a type. Methods carry real typed
// signatures, so there is no separate method signature table.
type ImplDecl struct {
	Stem    string
	Type    string // owning type name
	Methods []Method
}

func (d *FnDecl) isDecl()        {}
func (d *TypeDecl) isDecl()      {}
func (d *InterfaceDecl) isDecl() {}
func (d *ImplDecl) isDecl()      {}

func (d *FnDecl) stem() string        { return d.Stem }
func (d *TypeDecl) stem() string      { return d.Stem }
func (d *InterfaceDecl) stem() string { return d.Stem }
func (d *ImplDecl) stem() string      { return d.Stem }

// Method is a method definition inside an ImplDecl. Recv classifies self and
// RecvType is the receiver type; TypeParams are the method's own type parameters
// (translate emits a real Go generic method, so a method may introduce them).
type Method struct {
	Export     ExportLevel
	Name       string
	Recv       Receiver
	RecvType   types.Type
	TypeParams []TypeParam
	Params     []Param
	Result     types.Type
	Body       *Block
}

// MethodSig is a method signature inside an InterfaceDecl.
type MethodSig struct {
	Name   string
	Recv   Receiver
	Params []Param
	Result types.Type
}

// AliasDecl is a transparent type alias `using Name<params> = Target` — it lowers
// to a Go type alias (`type Name[P any] = Target`). Uses resolve to the target
// during checking; the declaration is emitted so an importing package sees it.
type AliasDecl struct {
	Stem       string
	Export     ExportLevel
	Name       string
	TypeParams []TypeParam
	Target     types.Type
}

func (d *AliasDecl) isDecl()      {}
func (d *AliasDecl) stem() string { return d.Stem }

// ReexportDecl is a value re-export `pub using name = path::item` (MODULES.md §9):
// it lowers to a Go `var Name = Target` binding the re-exported function value.
// Target is the resolved reference (a sibling top-level function or an imported
// package's function).
type ReexportDecl struct {
	Stem   string
	Export ExportLevel
	Name   string
	Target Expr
}

func (d *ReexportDecl) isDecl()      {}
func (d *ReexportDecl) stem() string { return d.Stem }

// TypeBody is the right-hand side of a TypeDecl.
type TypeBody interface {
	isTypeBody()
}

// SumBody is a constructor ADT `C1(…) | C2 | …`.
type SumBody struct {
	Variants []Variant
}

// RecordBody is `{ f1: T1, … }`.
type RecordBody struct {
	Fields []Field
}

// AliasBody is a nominal newtype `type Name = T`.
type AliasBody struct {
	Type types.Type
}

func (*SumBody) isTypeBody()    {}
func (*RecordBody) isTypeBody() {}
func (*AliasBody) isTypeBody()  {}

// Variant is one ADT constructor. Fields is empty for a niladic variant; when
// IsRecord the payload was written in record form (fields are named).
type Variant struct {
	Name     string
	Fields   []Field
	IsRecord bool
}
