package sema

import (
	"strconv"
	"strings"

	"rei/internal/ast"
	"rei/internal/ffi"
	"rei/internal/types"
)

// Import handling (DYNAMICS.md §6): each `import "pkg"` loads the Go package and
// surfaces its exports; `pkg.fn(ā)` is then a foreign call resolved against the
// surfaced signatures.

func (c *checker) loadImports(m *ast.Module) {
	for _, imp := range m.Imports {
		path, err := strconv.Unquote(imp.Path)
		if err != nil {
			c.bag.Errorf(posOf(imp), "malformed import path %s", imp.Path)
			continue
		}
		name := imp.Alias
		if name == "" {
			name = path
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				name = name[i+1:]
			}
		}
		// A rei-module import (resolved by the project builder) surfaces that
		// module's exported functions and types; everything else is a Go FFI
		// package. Exported types are registered under their Go-qualified name
		// (e.g. "geom.Shape") so resolution, construction, and matching flow
		// through the ordinary c.adts/c.records lookups and codegen emits the
		// right `pkg.Type`.
		if iface, ok := c.reiDeps[path]; ok {
			c.reiModules[name] = iface
			c.info.ReiModules[name] = iface
			local, pkg := iface.localTypeNames(), iface.GoPkgName
			for tn, a := range iface.ADTs {
				q := pkg + "." + tn
				vs := make([]*variantDef, len(a.variants))
				for i, v := range a.variants {
					fields := make([]types.Type, len(v.fields))
					for j, ft := range v.fields {
						fields[j] = qualifyType(ft, local, pkg)
					}
					vs[i] = &variantDef{name: v.name, fields: fields, fieldNames: v.fieldNames, isRecord: v.isRecord}
				}
				c.adts[q] = &adtDef{name: q, params: a.params, paramBounds: a.paramBounds, variants: vs}
			}
			for tn, r := range iface.Records {
				q := pkg + "." + tn
				fields := make([]fieldDef, len(r.fields))
				for i, f := range r.fields {
					fields[i] = fieldDef{name: f.name, typ: qualifyType(f.typ, local, pkg)}
				}
				c.records[q] = &recordDef{name: q, params: r.params, paramBounds: r.paramBounds, fields: fields}
			}
			continue
		}
		pkg, err := ffi.Load(path)
		if err != nil {
			c.bag.Errorf(posOf(imp), "cannot import %q: %v", path, err)
			continue
		}
		c.imports[name] = pkg
		c.info.FFI[name] = pkg
		// Surface the package's named types (and any they transitively reference)
		// into the foreign-type registry, so method calls on foreign values resolve
		// and codegen can qualify/import each type.
		for qual, ft := range pkg.Types {
			c.foreignTypes[qual] = ft
			c.info.ForeignTypes[qual] = ft
		}
	}
}

// synthFFICall types a foreign call `pkg.fn(ā)` against the surfaced signature. A
// generic Go function is instantiated with fresh metavariables (its translated
// bounds becoming obligations), exactly like a polymorphic rei call (S-Var).
func (c *checker) synthFFICall(pkg *ffi.Package, e *ast.MethodCall) types.Type {
	sig, ok := pkg.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "package %q has no exported function %q (or its signature is unsupported)", pkg.Path, e.Name)
		return c.fresh()
	}
	params, result := sig.Params, sig.Result
	if len(sig.Vars) > 0 {
		sch := &types.Scheme{Vars: sig.Vars, Bounds: sig.Bounds, Type: &types.Fn{Params: sig.Params, Result: sig.Result}}
		if inst, ok := types.Force(c.instantiate(sch, posOf(e))).(*types.Fn); ok {
			params, result = inst.Params, inst.Result
		}
	}
	if len(e.Args) != len(params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", pkg.Path, e.Name, len(params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(params) {
			c.checkExpr(arg, params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return c.record(e, result)
}
