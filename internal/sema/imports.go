package sema

import (
	"strconv"
	"strings"

	"rei.dev/syntax/ast"
	"rei/internal/ffi"
	"rei/internal/types"
)

// Import handling (DYNAMICS.md §6): each `import "pkg"` loads the Go package and
// surfaces its exports; `pkg.fn(ā)` is then a foreign call resolved against the
// surfaced signatures.

func (c *checker) loadImports(m *ast.Module) {
	imported := map[string]bool{}
	for _, imp := range m.Imports {
		path, err := strconv.Unquote(imp.Path)
		if err != nil {
			c.bag.Errorf(posOf(imp), "malformed import path %s", imp.Path)
			continue
		}
		imported[path] = true
		name := imp.Alias
		if name == "" {
			name = path
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				name = name[i+1:]
			}
		}
		// A rei-module import (resolved by the project builder) surfaces that
		// module's exported functions and types; everything else is a Go FFI
		// package.
		if iface, ok := c.reiDeps[path]; ok {
			c.surfaceReiModule(name, iface)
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
	// Transitive rei dependencies (resolved by the builder but NOT directly
	// imported here) are surfaced types-only: their types become inspectable under
	// their Go-qualified names so a value this module obtains from a direct import
	// can be used (field access, methods, match), but they get no local module name
	// — exactly Go/Rust, where such a type is usable yet not nameable without its
	// own import.
	for path, iface := range c.reiDeps {
		if !imported[path] {
			c.surfaceReiTypes(iface)
		}
	}
}

// surfaceReiModule registers an imported rei module's entire interface into the
// checker under Go-qualified names ("geom.Shape"), so cross-module references
// resolve through the ordinary c.adts/c.records/c.ifaces/c.methods lookups,
// entailment finds the dependency's derived/bounded capabilities, and codegen
// emits the right `pkg.Type`. The interface is the same canonical value whether
// it came from an in-process sibling or was decoded from a `.d.rei`, so this one
// projection serves both — there is no separate "external dependency" path that
// could surface a different view.
func (c *checker) surfaceReiModule(name string, iface *ModuleIface) {
	c.reiModules[name] = iface
	c.info.ReiModules[name] = iface
	c.surfaceReiTypes(iface)
}

// surfaceReiTypes registers a rei module's types, methods, and aliases under their
// Go-qualified names, WITHOUT binding it to a local import name. It is the part of
// surfacing that applies even to a transitively-referenced dependency (one this
// module does not import directly): the types become inspectable, but there is no
// local name to call `mod.fn(…)` or write `mod.T` through.
func (c *checker) surfaceReiTypes(iface *ModuleIface) {
	local, pkg := iface.localTypeNames(), iface.GoPkgName
	if pkg != "" {
		c.info.ReiTypeModules[pkg] = iface
	}
	qual := func(t types.Type) types.Type { return qualifyType(t, local, pkg) }
	qualCon := func(con *types.Con) *types.Con { return qual(con).(*types.Con) }
	qualBounds := func(pb [][]*types.Con) [][]*types.Con {
		if pb == nil {
			return nil
		}
		out := make([][]*types.Con, len(pb))
		for i, caps := range pb {
			for _, cc := range caps {
				out[i] = append(out[i], qualCon(cc))
			}
		}
		return out
	}

	for tn, a := range iface.ADTs {
		q := pkg + "." + tn
		vs := make([]*variantDef, len(a.variants))
		for i, v := range a.variants {
			fields := make([]types.Type, len(v.fields))
			for j, ft := range v.fields {
				fields[j] = qual(ft)
			}
			vs[i] = &variantDef{name: v.name, fields: fields, fieldNames: v.fieldNames, isRecord: v.isRecord}
		}
		c.adts[q] = &adtDef{name: q, params: a.params, paramBounds: qualBounds(a.paramBounds), derives: a.derives, variants: vs}
		if a.derives != nil {
			c.derives[q] = a.derives
		}
	}
	for tn, r := range iface.Records {
		q := pkg + "." + tn
		fields := make([]fieldDef, len(r.fields))
		for i, f := range r.fields {
			fields[i] = fieldDef{name: f.name, typ: qual(f.typ)}
		}
		c.records[q] = &recordDef{name: q, params: r.params, paramBounds: qualBounds(r.paramBounds), derives: r.derives, fields: fields}
		if r.derives != nil {
			c.derives[q] = r.derives
		}
	}
	for tn, d := range iface.Interfaces {
		q := pkg + "." + tn
		embeds := make([]*types.Con, len(d.embeds))
		for i, e := range d.embeds {
			embeds[i] = qualCon(e)
		}
		methods := make([]*methodInfo, len(d.methods))
		for i, m := range d.methods {
			methods[i] = qualMethod(m, qual)
		}
		c.ifaces[q] = &ifaceDef{name: q, params: d.params, embeds: embeds, methods: methods}
	}
	for owner, ms := range iface.Methods {
		q := pkg + "." + owner
		qm := make(map[string]*methodInfo, len(ms))
		for mn, m := range ms {
			qm[mn] = qualMethod(m, qual)
		}
		c.methods[q] = qm
	}
	for name, ad := range iface.Aliases {
		// A transparent alias: record its parameters and (qualified) target so
		// `mod.Alias<ā>` expands to it. resolveType consults c.reiAliases before
		// treating mod.T as nominal. Parameters are the alias's own Vars (left
		// intact); only the target's references to this module's types are qualified.
		c.reiAliases[pkg+"."+name] = &aliasDef{params: ad.params, target: qual(ad.target)}
	}
}

// qualMethod returns a copy of a method's signature with its parameter and result
// types qualified (its receiver kind and the owner/interface type variables it
// references are left intact).
func qualMethod(m *methodInfo, qual func(types.Type) types.Type) *methodInfo {
	params := make([]types.Type, len(m.params))
	for i, p := range m.params {
		params[i] = qual(p)
	}
	return &methodInfo{name: m.name, recv: m.recv, params: params, result: qual(m.result)}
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
