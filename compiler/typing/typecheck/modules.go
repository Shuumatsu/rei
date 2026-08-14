package typecheck

import (
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/ir/iface"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

// Cross-module references (the rei side of the module system): a rei `import` of
// another rei module surfaces that module's `pub` functions, and `mod.fn(ā)` is
// then a cross-module call resolved against the surfaced schemes — the rei-typed
// analogue of the FFI path in imports.go.

// CheckBootstrap checks a standard-library module. The std modules *define* the
// prelude types (Option, Result) themselves, so they are checked WITHOUT the
// built-in prelude registered (which would otherwise collide). Otherwise it is
// identical to CheckModule.
func CheckBootstrap(m *ast.Module, reiDeps map[string]*iface.Module) (*Info, *iface.Module, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.loadImports(m)
	c.collect(m)
	c.check(m)
	return c.info, c.exportedIface(m), bag
}

// synthReiModuleCall types a cross-module call `mod.fn(ā)` against the exported
// scheme surfaced by the imported rei module (mirrors synthFFICall). The scheme's
// references to the module's own types — and its declared bounds — are qualified
// for this importer, so the call's capability obligations discharge against the
// dependency's interfaces/derived types registered under their qualified names.
func (c *checker) synthReiModuleCall(dep *iface.Module, e *ast.MethodCall) types.Type {
	sch, ok := dep.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "module %q has no exported function %q", dep.GoPkgName, e.Name)
		return c.fresh()
	}
	qsch := newImporter(dep.LocalTypeNames(), dep.GoPkgName).scheme(sch)
	inst, targs := c.instantiateArgs(qsch, posOf(e))
	if len(targs) > 0 {
		// Record the instantiation so codegen emits explicit Go type arguments on the
		// cross-package call (e.g. `list.Reverse[int](xs)`). Go cannot infer a type
		// parameter that occurs only inside an interface-typed (ADT) argument.
		c.info.CallTypeArgs[e] = targs
	}
	ft, ok := types.Force(inst).(*types.Fn)
	if !ok {
		return c.fresh()
	}
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", dep.GoPkgName, e.Name, len(ft.Params), len(e.Args))
	}
	c.checkArgs(e.Args, ft.Params, nil)
	return c.record(e, ft.Result)
}
