package sema

import (
	"rei/internal/ast"
	"rei/internal/types"
)

// Cross-module references (the rei side of the module system): a rei `import` of
// another rei module surfaces that module's `pub` functions, and `mod.fn(ā)` is
// then a cross-module call resolved against the surfaced schemes — the rei-typed
// analogue of the FFI path in imports.go.

// ModuleIface is the exported (`pub`) surface of a compiled rei module together
// with the Go binding the driver assigns it: Funcs lets a dependent module be
// type-checked, while GoImportPath/GoPkgName let codegen qualify cross-module
// references and emit the right Go import.
type ModuleIface struct {
	GoImportPath string                   // e.g. "reimain/mathx"
	GoPkgName    string                   // e.g. "mathx" (the Go selector)
	Funcs        map[string]*types.Scheme // exported function name -> scheme
}

// exportedIface gathers a checked module's `pub` function signatures into its
// interface. The Go binding fields are filled by the driver after checking.
func (c *checker) exportedIface(m *ast.Module) *ModuleIface {
	iface := &ModuleIface{Funcs: map[string]*types.Scheme{}}
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok && fn.Pub {
			if sch, ok := c.sigma[fn.Name]; ok {
				iface.Funcs[fn.Name] = sch
			}
		}
	}
	return iface
}

// synthReiModuleCall types a cross-module call `mod.fn(ā)` against the exported
// scheme surfaced by the imported rei module (mirrors synthFFICall).
func (c *checker) synthReiModuleCall(iface *ModuleIface, e *ast.MethodCall) types.Type {
	sch, ok := iface.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "module %q has no exported function %q", iface.GoPkgName, e.Name)
		return c.fresh()
	}
	ft, ok := types.Force(c.instantiate(sch, posOf(e))).(*types.Fn)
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
