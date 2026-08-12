package typecheck

import (
	"strconv"
	"strings"

	"rei.dev/compiler/ffi"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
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
		// A toolchain-shipped standard-library package (rei.dev/std/list, …): resolved
		// from embedded source, so it needs no go.mod entry — exactly like Go's stdlib.
		if iface, ok := stdLibIface(path); ok {
			c.surfaceReiModule(name, iface)
			continue
		}
		pkg, err := c.loadFFI(path)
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

// loadFFI loads a Go package, going through the shared loader cache when one was
// supplied so a package imported by many modules runs packages.Load just once
// (REVIEW.md M4); otherwise it loads uncached.
func (c *checker) loadFFI(path string) (*ffi.Package, error) {
	if c.loader != nil {
		return c.loader.Load(path, c.dir)
	}
	return ffi.Load(path, c.dir)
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

	// Every def is deep-copied (cloneADT/Record/Iface/Alias) BEFORE qualification,
	// so each importing checker owns a private copy with its own fresh parameter
	// Vars rather than aliasing the published *ModuleIface (which many importers, and
	// the LSP concurrently, share). Qualification then rewrites the copy's type
	// references in place — Vars are left untouched by qual, so the clone's
	// parameter identity survives (M2). An owner type and its methods are cloned with
	// the SAME parameter renaming (ownerSub) so paramSubVars still lines up.
	ownerSub := map[string]map[*types.Var]types.Type{}
	for tn, a := range iface.ADTs {
		q := pkg + "." + tn
		cl, sub := cloneADTSub(a)
		ownerSub[tn] = sub
		for _, v := range cl.variants {
			for j, ft := range v.fields {
				v.fields[j] = qual(ft)
			}
		}
		c.adts[q] = &adtDef{name: q, params: cl.params, paramBounds: qualBounds(cl.paramBounds), derives: cl.derives, variants: cl.variants}
		if cl.derives != nil {
			c.derives[q] = cl.derives
		}
	}
	for tn, r := range iface.Records {
		q := pkg + "." + tn
		cl, sub := cloneRecordSub(r)
		ownerSub[tn] = sub
		for i, f := range cl.fields {
			cl.fields[i].typ = qual(f.typ)
		}
		c.records[q] = &recordDef{name: q, params: cl.params, paramBounds: qualBounds(cl.paramBounds), derives: cl.derives, fields: cl.fields}
		if cl.derives != nil {
			c.derives[q] = cl.derives
		}
	}
	for tn, d := range iface.Interfaces {
		q := pkg + "." + tn
		cl := cloneIface(d)
		embeds := make([]*types.Con, len(cl.embeds))
		for i, e := range cl.embeds {
			embeds[i] = qualCon(e)
		}
		methods := make([]*methodInfo, len(cl.methods))
		for i, m := range cl.methods {
			methods[i] = qualMethod(m, qual)
		}
		c.ifaces[q] = &ifaceDef{name: q, params: cl.params, embeds: embeds, methods: methods}
	}
	for owner, ms := range iface.Methods {
		q := pkg + "." + owner
		cl := cloneMethods(ms, ownerSub[owner])
		qm := make(map[string]*methodInfo, len(cl))
		for mn, m := range cl {
			qm[mn] = qualMethod(m, qual)
		}
		c.methods[q] = qm
	}
	for name, ad := range iface.Aliases {
		// A transparent alias: record its parameters and (qualified) target so
		// `mod.Alias<ā>` expands to it. resolveType consults c.reiAliases before
		// treating mod.T as nominal. The alias is deep-copied (fresh params) and only
		// the target's references to this module's types are qualified.
		cl := cloneAlias(ad)
		c.reiAliases[pkg+"."+name] = &aliasDef{params: cl.params, target: qual(cl.target)}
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
		c.bag.Errorf(posOf(e), "package %q has no exported function %q", pkg.Path, e.Name)
		return c.fresh()
	}
	// An opaque function imported successfully but has a part with no rei form
	// (DYNAMICS.md §6). It is nameable but uncallable: surface the precise reason.
	if sig.Opaque != "" {
		c.bag.Errorf(posOf(e), "cannot call %s.%s: %s", pkg.Name, e.Name, sig.Opaque)
		return c.fresh()
	}
	params, result := sig.Params, sig.Result
	if len(sig.Vars) > 0 {
		sch := &types.Scheme{Vars: sig.Vars, Bounds: sig.Bounds, Type: &types.Fn{Params: sig.Params, Result: sig.Result}}
		if inst, ok := types.Force(c.instantiate(sch, posOf(e))).(*types.Fn); ok {
			params, result = inst.Params, inst.Result
		}
	}
	c.checkFFIArgs(e, pkg.Path+"."+e.Name, params, sig.Variadic)
	return c.record(e, result)
}

// checkFFIArgs type-checks the arguments of a foreign call against its surfaced
// parameters. For a non-variadic signature the arity must match exactly. For a
// variadic Go function the last entry of params is the element type U, and the
// call is variadic-arity (DYNAMICS.md §6): the leading fixed params are checked
// positionally, then ZERO or more trailing args are each checked against U (with
// coercion, so e.g. anything coerces into a `...any`'s Dynamic). who is the
// "pkg.name" used in diagnostics.
func (c *checker) checkFFIArgs(e *ast.MethodCall, who string, params []types.Type, variadic bool) {
	if !variadic {
		if len(e.Args) != len(params) {
			c.bag.Errorf(posOf(e), "%s expects %d argument(s), found %d", who, len(params), len(e.Args))
		}
		c.checkArgs(e.Args, params, nil)
		return
	}
	// Variadic: params[len-1] is the element type U; everything before it is fixed.
	fixed := len(params) - 1
	elem := params[fixed]
	if len(e.Args) < fixed {
		c.bag.Errorf(posOf(e), "%s expects at least %d argument(s), found %d", who, fixed, len(e.Args))
	}
	for i, arg := range e.Args {
		switch {
		case i < fixed:
			c.checkExpr(arg, params[i])
		default:
			c.checkExpr(arg, elem)
		}
	}
}
