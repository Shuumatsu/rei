package sema

import (
	"rei/internal/ast"
	"rei/internal/diag"
	"rei/internal/types"
)

// Cross-module references (the rei side of the module system): a rei `import` of
// another rei module surfaces that module's `pub` functions, and `mod.fn(ā)` is
// then a cross-module call resolved against the surfaced schemes — the rei-typed
// analogue of the FFI path in imports.go.

// ModuleIface is the exported (`pub`) surface of a compiled rei module together
// with the Go binding the driver assigns it: Funcs/ADTs/Records let a dependent
// module be type-checked, while GoImportPath/GoPkgName let codegen qualify
// cross-module references and emit the right Go import. TypeDecls carries the
// exported `pub type` declarations so codegen can recover variant/field names.
type ModuleIface struct {
	GoImportPath string                   // e.g. "reimain/mathx"
	GoPkgName    string                   // e.g. "mathx" (the Go selector)
	Funcs        map[string]*types.Scheme // exported function name -> scheme
	ADTs         map[string]*adtDef       // exported sum type -> definition (by bare name)
	Records      map[string]*recordDef    // exported record type -> definition (by bare name)
	TypeDecls    []*ast.TypeDecl          // exported `pub type` decls, for codegen
}

// exportedIface gathers a checked module's `pub` functions and types into its
// interface. The Go binding fields are filled by the driver after checking.
func (c *checker) exportedIface(m *ast.Module) *ModuleIface {
	iface := &ModuleIface{
		Funcs:   map[string]*types.Scheme{},
		ADTs:    map[string]*adtDef{},
		Records: map[string]*recordDef{},
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.FnDecl:
			if d.Pub {
				if sch, ok := c.sigma[d.Name]; ok {
					iface.Funcs[d.Name] = sch
				}
			}
		case *ast.TypeDecl:
			if d.Pub {
				iface.TypeDecls = append(iface.TypeDecls, d)
				if a, ok := c.adts[d.Name]; ok {
					iface.ADTs[d.Name] = a
				}
				if r, ok := c.records[d.Name]; ok {
					iface.Records[d.Name] = r
				}
			}
		}
	}
	return iface
}

// CheckBootstrap checks a standard-library module. The std modules *define* the
// prelude types (Option, Result) themselves, so they are checked WITHOUT the
// built-in prelude registered (which would otherwise collide). Otherwise it is
// identical to CheckModule.
func CheckBootstrap(m *ast.Module, reiDeps map[string]*ModuleIface) (*Info, *ModuleIface, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.loadImports(m)
	c.collect(m)
	c.check(m)
	return c.info, c.exportedIface(m), bag
}

// localTypeNames is the set of a module's own exported type names — references to
// them inside its schemes/defs are bare and must be qualified for the importer.
func (m *ModuleIface) localTypeNames() map[string]bool {
	s := map[string]bool{}
	for tn := range m.ADTs {
		s[tn] = true
	}
	for tn := range m.Records {
		s[tn] = true
	}
	return s
}

// qualifyType rewrites references to a module's own types (`Con{"Shape"}`) into
// the Go-qualified names the importer registered them under (`Con{"geom.Shape"}`),
// recursing through compound types. Type variables and metas are left untouched.
func qualifyType(t types.Type, local map[string]bool, prefix string) types.Type {
	switch t := t.(type) {
	case *types.Con:
		name := t.Name
		if local[name] {
			name = prefix + "." + name
		}
		if len(t.Args) == 0 {
			return &types.Con{Name: name}
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = qualifyType(a, local, prefix)
		}
		return &types.Con{Name: name, Args: args}
	case *types.Fn:
		params := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = qualifyType(p, local, prefix)
		}
		return &types.Fn{Params: params, Result: qualifyType(t.Result, local, prefix)}
	case *types.Tuple:
		elems := make([]types.Type, len(t.Elems))
		for i, el := range t.Elems {
			elems[i] = qualifyType(el, local, prefix)
		}
		return &types.Tuple{Elems: elems}
	case *types.Ref:
		return &types.Ref{Mut: t.Mut, Elem: qualifyType(t.Elem, local, prefix)}
	default:
		return t
	}
}

// synthReiModuleCall types a cross-module call `mod.fn(ā)` against the exported
// scheme surfaced by the imported rei module (mirrors synthFFICall). The scheme's
// references to the module's own types are qualified for this importer.
func (c *checker) synthReiModuleCall(iface *ModuleIface, e *ast.MethodCall) types.Type {
	sch, ok := iface.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "module %q has no exported function %q", iface.GoPkgName, e.Name)
		return c.fresh()
	}
	inst := qualifyType(types.Force(c.instantiate(sch, posOf(e))), iface.localTypeNames(), iface.GoPkgName)
	ft, ok := inst.(*types.Fn)
	if !ok {
		return c.fresh()
	}
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", iface.GoPkgName, e.Name, len(ft.Params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(ft.Params) {
			c.checkExpr(arg, ft.Params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return c.record(e, ft.Result)
}
