package typecheck

import (
	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
	"rei.dev/iface"
	"rei.dev/surface"
)

// Resolver is the resolved model the elaborator reads to lower the surface AST to
// core. It exposes exactly the checker's post-check knowledge the lift needs —
// declared record/ADT/interface/alias shapes, method signatures, imported modules,
// foreign packages, and type resolution — as exported value shapes, so the
// elaborator depends on this interface, never on the checker's internals. *checker
// implements it. (Decouples typecheck ↔ elaborate; keeps the no-side-table win.)
type Resolver interface {
	Record(name string) (RecordShape, bool)
	ADT(name string) (ADTShape, bool)
	Variant(owner, variant string) (VariantShape, bool)
	Method(owner, name string) (MethodShape, bool)
	Iface(name string) (IfaceShape, bool)
	Alias(name string) (AliasShape, bool)
	ReiModule(name string) (*iface.Module, bool)
	FFIPackage(name string) (*ffi.Package, bool)
	ForeignType(name string) (ForeignTypeShape, bool)
	ResolveType(t surface.Type) types.Type
}

type ForeignFieldShape struct {
	ReiName    string
	GoName     string
	Type       types.Type
	UnoptPtr   bool
	UnoptSlice bool
	UnoptErr   bool
	UnoptIface bool
}

type ForeignMethodShape struct {
	GoName   string
	Variadic bool
}

type ForeignTypeShape struct {
	Name       string
	PkgName    string
	ImportPath string
	IsStruct   bool
	Fields     []ForeignFieldShape
	Methods    map[string]ForeignMethodShape
}

// FieldShape is one record field: its name and resolved type.
type FieldShape struct {
	Name string
	Type types.Type
}

// RecordShape is a declared record type: its parameters (+ their `where` bounds)
// and ordered fields.
type RecordShape struct {
	Params      []*types.Var
	ParamBounds [][]*types.Con
	Fields      []FieldShape
}

// VariantShape is one ADT variant: its name, field types (positional order), field
// labels (record-form; aligned with Fields), and whether it was declared in record
// form.
type VariantShape struct {
	Name       string
	Fields     []types.Type
	FieldNames []string
	IsRecord   bool
}

// ADTShape is a declared sum type: its parameters (+ bounds) and variants.
type ADTShape struct {
	Params      []*types.Var
	ParamBounds [][]*types.Con
	Variants    []VariantShape
}

// MethodShape is a method signature: receiver kind, parameter/result types, and the
// method's own type parameters (a generic method).
type MethodShape struct {
	Name    string
	Recv    surface.Receiver
	Params  []types.Type
	Result  types.Type
	TParams []*types.Var
}

// IfaceShape is a declared interface: its parameters, embedded interfaces, and
// method signatures.
type IfaceShape struct {
	Params  []*types.Var
	Embeds  []*types.Con
	Methods []MethodShape
}

// AliasShape is a transparent type alias: its parameters and resolved target.
type AliasShape struct {
	Params []*types.Var
	Target types.Type
}

func (c *checker) Record(name string) (RecordShape, bool) {
	r, ok := c.records[name]
	if !ok {
		return RecordShape{}, false
	}
	rs := RecordShape{Params: r.params, ParamBounds: r.paramBounds}
	for _, f := range r.fields {
		rs.Fields = append(rs.Fields, FieldShape{Name: f.name, Type: f.typ})
	}
	return rs, true
}

func (c *checker) ADT(name string) (ADTShape, bool) {
	a, ok := c.adts[name]
	if !ok {
		return ADTShape{}, false
	}
	return ADTShape{Params: a.params, ParamBounds: a.paramBounds, Variants: variantShapes(a.variants)}, true
}

func (c *checker) Variant(owner, variant string) (VariantShape, bool) {
	a, ok := c.adts[owner]
	if !ok {
		return VariantShape{}, false
	}
	v, ok := a.variant(variant)
	if !ok {
		return VariantShape{}, false
	}
	return variantShape(v), true
}

func variantShapes(vs []*variantDef) []VariantShape {
	out := make([]VariantShape, len(vs))
	for i, v := range vs {
		out[i] = variantShape(v)
	}
	return out
}

func variantShape(v *variantDef) VariantShape {
	return VariantShape{Name: v.name, Fields: v.fields, FieldNames: v.fieldNames, IsRecord: v.isRecord}
}

func (c *checker) Method(owner, name string) (MethodShape, bool) {
	m := c.methods[owner][name]
	if m == nil {
		return MethodShape{}, false
	}
	return methodShape(m), true
}

func methodShape(m *methodInfo) MethodShape {
	return MethodShape{Name: m.name, Recv: m.recv, Params: m.params, Result: m.result, TParams: m.tparams}
}

func (c *checker) Iface(name string) (IfaceShape, bool) {
	d, ok := c.ifaces[name]
	if !ok {
		return IfaceShape{}, false
	}
	is := IfaceShape{Params: d.params, Embeds: d.embeds}
	for _, m := range d.methods {
		is.Methods = append(is.Methods, methodShape(m))
	}
	return is, true
}

func (c *checker) Alias(name string) (AliasShape, bool) {
	a, ok := c.aliases[name]
	if !ok || a.target == nil {
		return AliasShape{}, false
	}
	return AliasShape{Params: a.params, Target: a.target}, true
}

func (c *checker) ReiModule(name string) (*iface.Module, bool) {
	m, ok := c.reiModules[name]
	return m, ok
}

func (c *checker) FFIPackage(name string) (*ffi.Package, bool) {
	p, ok := c.imports[name]
	return p, ok
}

func (c *checker) ForeignType(name string) (ForeignTypeShape, bool) {
	ft, ok := c.foreignTypes[name]
	if !ok || ft == nil {
		return ForeignTypeShape{}, false
	}
	shape := ForeignTypeShape{
		Name:       ft.Name,
		PkgName:    ft.PkgName,
		ImportPath: ft.ImportPath,
		IsStruct:   ft.IsStruct,
		Methods:    make(map[string]ForeignMethodShape, len(ft.Methods)),
	}
	for _, f := range ft.Fields {
		shape.Fields = append(shape.Fields, ForeignFieldShape{
			ReiName:    f.ReiName,
			GoName:     f.GoName,
			Type:       f.Type,
			UnoptPtr:   f.UnoptPtr,
			UnoptSlice: f.UnoptSlice,
			UnoptErr:   f.UnoptErr,
			UnoptIface: f.UnoptIface,
		})
	}
	for name, sig := range ft.Methods {
		if sig != nil && sig.Opaque == "" {
			shape.Methods[name] = ForeignMethodShape{GoName: sig.GoName, Variadic: sig.Variadic}
		}
	}
	return shape, true
}

func (c *checker) ResolveType(t surface.Type) types.Type { return c.resolveType(t) }
