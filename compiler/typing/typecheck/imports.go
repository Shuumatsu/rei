package typecheck

import (
	"strconv"
	"strings"

	"rei.dev/iface"

	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// Import handling (FFI.md): each `import "pkg"` loads the Go package and
// surfaces its exports; `pkg.fn(ā)` is then a foreign call resolved against the
// surfaced signatures.

func (c *checker) loadImports(m *surface.Module) {
	imported := map[string]bool{}
	pathAliases := map[string]string{}
	for _, imp := range m.Imports {
		path, err := strconv.Unquote(imp.Path)
		if err == nil && imp.Alias != "" {
			pathAliases[path] = imp.Alias
		}
	}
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
		pkg = rewriteFFIAliases(pkg, name, pathAliases)
		c.imports[name] = pkg
		c.info.FFI[name] = pkg
		// Surface the package's named types (and any they transitively reference)
		// into the foreign-type registry, so method calls on foreign values resolve
		// and codegen can qualify/import each type.
		for qual, ft := range pkg.Types {
			c.foreignTypes[qual] = ft
			if len(ft.Derives) > 0 {
				caps := map[string]bool{}
				for _, d := range ft.Derives {
					caps[d] = true
				}
				c.derives[qual] = caps
			}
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

func rewriteFFIAliases(pkg *ffi.Package, selfName string, pathAliases map[string]string) *ffi.Package {
	qualMap := map[string]string{}
	for qual, ft := range pkg.Types {
		targetSel := ft.PkgName
		if ft.ImportPath == pkg.Path && selfName != "" {
			targetSel = selfName
		} else if al, ok := pathAliases[ft.ImportPath]; ok && al != "" {
			targetSel = al
		}
		if i := strings.LastIndexByte(qual, '.'); i >= 0 {
			bare := qual[i+1:]
			newQual := targetSel + "." + bare
			if newQual != qual {
				qualMap[qual] = newQual
			}
		}
	}
	if len(qualMap) == 0 && (selfName == "" || selfName == pkg.Name) {
		return pkg
	}
	rw := func(t types.Type) types.Type {
		return types.Map(t, func(n types.Type) types.Type {
			if c, ok := n.(*types.Con); ok {
				if nq, found := qualMap[c.Name]; found {
					return &types.Con{Name: nq, Args: c.Args}
				}
			}
			return n
		})
	}
	rwSig := func(s *ffi.FnSig) *ffi.FnSig {
		if s == nil || s.Opaque != "" {
			return s
		}
		cp := *s
		cp.Params = make([]types.Type, len(s.Params))
		for i, p := range s.Params {
			cp.Params[i] = rw(p)
		}
		cp.Result = rw(s.Result)
		return &cp
	}
	effSelf := pkg.Name
	if selfName != "" {
		effSelf = selfName
	}
	out := &ffi.Package{
		Path:   pkg.Path,
		Name:   effSelf,
		Funcs:  make(map[string]*ffi.FnSig, len(pkg.Funcs)),
		Values: make(map[string]*ffi.ValueSig, len(pkg.Values)),
		Types:  make(map[string]*ffi.ForeignType, len(pkg.Types)),
	}
	for k, fn := range pkg.Funcs {
		out.Funcs[k] = rwSig(fn)
	}
	for k, v := range pkg.Values {
		out.Values[k] = &ffi.ValueSig{GoName: v.GoName, Type: rw(v.Type)}
	}
	for qual, ft := range pkg.Types {
		cp := *ft
		if ft.ImportPath == pkg.Path && selfName != "" {
			cp.PkgName = selfName
		} else if al, ok := pathAliases[ft.ImportPath]; ok && al != "" {
			cp.PkgName = al
		}
		if nq, found := qualMap[qual]; found {
			qual = nq
			cp.Name = nq
		}
		cp.Methods = make(map[string]*ffi.FnSig, len(ft.Methods))
		for mname, msig := range ft.Methods {
			cp.Methods[mname] = rwSig(msig)
		}
		cp.Fields = make([]ffi.ForeignField, len(ft.Fields))
		for i, f := range ft.Fields {
			f.Type = rw(f.Type)
			cp.Fields[i] = f
		}
		out.Types[qual] = &cp
	}
	return out
}

// surfaceReiModule registers an imported rei module's entire interface into the
// checker under Go-qualified names ("geom.Shape"), so cross-module references
// resolve through the ordinary c.adts/c.records/c.ifaces/c.methods lookups,
// entailment finds the dependency's derived/bounded capabilities, and codegen
// emits the right `pkg.Type`. The interface is the same canonical value whether
// it came from an in-process sibling or was decoded from a `.d.rei`, so this one
// projection serves both — there is no separate "external dependency" path that
// could surface a different view.
func (c *checker) surfaceReiModule(name string, dep *iface.Module) {
	if name != "" && name != dep.GoPkgName && !dep.SamePackage {
		aliased := *dep
		aliased.GoPkgName = name
		dep = &aliased
	}
	c.reiModules[name] = dep
	c.info.ReiModules[name] = dep
	c.surfaceReiTypes(dep)
}

// surfaceReiTypes registers a rei module's types, methods, and aliases under their
// Go-qualified names, WITHOUT binding it to a local import name. It is the part of
// surfacing that applies even to a transitively-referenced dependency (one this
// module does not import directly): the types become inspectable, but there is no
// local name to call `mod.fn(…)` or write `mod.T` through.
func (c *checker) surfaceReiTypes(dep *iface.Module) {
	local, pkg := dep.LocalTypeNames(), dep.GoPkgName
	if pkg != "" {
		c.info.ReiTypeModules[pkg] = dep
	}
	// One importer per owner type, reused when that type's methods are imported below,
	// so a method signature mentioning the owner's parameters resolves to the owner's
	// binders. Each importer allocates fresh Vars, which is what makes these
	// definitions private to this checker (the published interface stays immutable and
	// shareable — many importers, and the LSP concurrently, read the same value).
	imps := map[string]*importer{}
	imp := func(tn string) *importer {
		if im, ok := imps[tn]; ok {
			return im
		}
		im := newImporter(local, pkg)
		imps[tn] = im
		return im
	}
	for tn, a := range dep.ADTs {
		q := pkg + "." + tn
		c.adts[q] = imp(tn).adt(q, a)
		if a.Derives != nil {
			c.derives[q] = cloneCaps(a.Derives)
		}
	}
	for tn, r := range dep.Records {
		q := pkg + "." + tn
		c.records[q] = imp(tn).record(q, r)
		if r.Derives != nil {
			c.derives[q] = cloneCaps(r.Derives)
		}
	}
	for tn, d := range dep.Interfaces {
		q := pkg + "." + tn
		c.ifaces[q] = imp(tn).iface(q, d)
	}
	for owner, ms := range dep.Methods {
		c.methods[pkg+"."+owner] = imp(owner).methods(ms)
	}
	// A transparent alias: record its parameters and target so `mod.Alias<ā>` expands to
	// it. resolveType consults c.reiAliases before treating mod.T as nominal.
	for name, a := range dep.Aliases {
		c.reiAliases[pkg+"."+name] = newImporter(local, pkg).alias(a)
	}
}

// synthFFICall types a foreign call `pkg.fn(ā)` against the surfaced signature. A
// generic Go function is instantiated with fresh metavariables (its translated
// bounds becoming obligations), exactly like a polymorphic rei call (S-Var).
func (c *checker) synthFFICall(pkg *ffi.Package, e *surface.MethodCall) types.Type {
	sig, ok := pkg.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "package %q has no exported function %q", pkg.Path, e.Name)
		return c.fresh()
	}
	// An opaque function imported successfully but has a part with no rei form
	// (FFI.md). It is nameable but uncallable: surface the precise reason.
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
// call is variadic-arity (FFI.md): the leading fixed params are checked
// positionally, then ZERO or more trailing args are each checked against U (with
// coercion, so e.g. anything coerces into a `...any`'s Dynamic). who is the
// "pkg.name" used in diagnostics.
func (c *checker) checkFFIArgs(e *surface.MethodCall, who string, params []types.Type, variadic bool) {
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
