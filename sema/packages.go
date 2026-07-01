package sema

import (
	"maps"

	"rei.dev/shared/diag"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// CheckPackage checks a package — all the `.rei` files of one directory — as a
// single Go package with per-file namespaces (MODULES.md §3–§4). Each file's `pub`
// surface is visible to its siblings as `stem::item`; file-private declarations
// stay local; the whole directory emits one Go package. `files` maps each file's
// stem (its base name without `.rei`) to its parsed module; `externalDeps` are
// cross-package dependency interfaces keyed by import path. It returns each file's
// checked Info (by stem), the package's external interface, the set of external
// `(file, name)` declarations (keyed "stem\x00name", for codegen export levels), and
// merged diagnostics.
//
// Checking is two-pass so sibling files may reference one another freely, including
// mutual recursion (there is no intra-package import order): pass 1 computes every
// file's interface (sibling type references resolve leniently to nominal Cons via
// resolveType/c.siblings), then pass 2 checks each file's bodies with all siblings
// surfaced under their stems.
func CheckPackage(files map[string]*ast.Module, externalDeps map[string]*ModuleIface, cfg LoadConfig) (map[string]*Info, *ModuleIface, map[string]bool, *diag.Bag) {
	bag := &diag.Bag{}
	stems := sortedMapKeys(files)
	siblingSet := make(map[string]bool, len(files))
	for s := range files {
		siblingSet[s] = true
	}

	// Pass 1 — each file's interface. Siblings are not yet surfaced, so a `stem::T`
	// reference resolves leniently to a nominal Con; well-formedness is validated in
	// pass 2. Pass-1 diagnostics are discarded — pass 2 re-checks and reports.
	ifaces := make(map[string]*ModuleIface, len(files))
	for _, stem := range stems {
		c := newChecker(&diag.Bag{}, externalDeps)
		c.dir, c.loader, c.siblings = cfg.Dir, cfg.Loader, siblingSet
		c.registerPrelude()
		c.loadImports(files[stem])
		c.collect(files[stem])
		iface := c.exportedIface(files[stem])
		iface.GoPkgName = stem
		iface.SamePackage = true
		ifaces[stem] = iface
	}

	// A value re-export (`pub using f = sib::item`) targets a sibling file, so it can
	// only resolve once every file's interface exists — pass 1 builds each in isolation
	// (no siblings surfaced). Fold the re-exported schemes in now, before the package
	// interface is assembled from these per-file interfaces.
	resolveValueReexports(stems, files, ifaces)
	// Likewise a TYPE re-export (`pub using T = sib::T`) must carry the sibling's
	// record/ADT/interface STRUCTURE into the package surface, not a bare alias —
	// otherwise an importer sees an opaque name (MODULES.md §6.2 promotion).
	resolveTypeReexports(files, ifaces)

	// Pass 2 — check each file's bodies with all siblings surfaced under their stems.
	infos := make(map[string]*Info, len(files))
	for _, stem := range stems {
		c := newChecker(bag, externalDeps)
		c.dir, c.loader = cfg.Dir, cfg.Loader
		c.registerPrelude()
		for _, sib := range stems {
			if sib != stem {
				c.surfaceReiModule(sib, ifaces[sib])
			}
		}
		c.loadImports(files[stem])
		c.collect(files[stem])
		c.validateConstraints()
		c.validateDerives(files[stem])
		c.check(files[stem])
		infos[stem] = c.info
	}

	iface, external := packageInterface(ifaces)
	return infos, iface, external, bag
}

// packageInterface assembles a package's external interface — what another package
// importing it sees (MODULES.md §6) — and the set of `(file, name)` pairs that
// constitute it (keyed "stem\x00name"). The interface drives cross-package import
// resolution; the external set is the single source codegen consults to decide each
// declaration's Go export level (an external name is exported in Go; a
// package-internal or file-private one is not), so the facade rule lives in exactly
// one place.
//
// The facade is `package.rei` (MODULES.md §6, three tiers): a declaration is
// **external iff it is `pub` in the package's `package.rei`** (or re-exported there).
// A `pub` in a regular file is package-internal — visible to siblings as `stem::item`,
// never to other packages — and a package with no `package.rei` has no external
// surface at all (it is an entry/`main` or internal-only package).
func packageInterface(ifaces map[string]*ModuleIface) (*ModuleIface, map[string]bool) {
	external := map[string]bool{}
	out := newModuleIface()
	root, ok := ifaces["package"]
	if !ok {
		return out, external // no package.rei → no external surface (MODULES.md §6.1)
	}
	maps.Copy(out.Funcs, root.Funcs)
	maps.Copy(out.ADTs, root.ADTs)
	maps.Copy(out.Records, root.Records)
	maps.Copy(out.Interfaces, root.Interfaces)
	maps.Copy(out.Aliases, root.Aliases)
	maps.Copy(out.Methods, root.Methods)
	out.Deps = append([]string(nil), root.Deps...)
	for n := range root.Funcs {
		external["package\x00"+n] = true
	}
	for n := range root.ADTs {
		external["package\x00"+n] = true
	}
	for n := range root.Records {
		external["package\x00"+n] = true
	}
	for n := range root.Aliases {
		external["package\x00"+n] = true
	}
	for n := range root.Interfaces {
		external["package\x00"+n] = true
	}
	return out, external
}

// FnSchemeKey is the file-qualified key under which a package's merged FnScheme
// map holds a top-level function's scheme. A package's per-file Infos each key
// FnScheme by bare name (unique within a file); merging them requires the file
// stem, because two files may each define a `pub fn` of the same name — distinct
// Go functions with distinct signatures. Codegen looks a function's scheme up by
// this same key so it never picks up a same-named sibling's signature.
func FnSchemeKey(file, name string) string { return file + "\x00" + name }

// MergeFnSchemes assembles a package's function schemes from its per-file Infos,
// keyed by FnSchemeKey(stem, name), so same-named functions across files stay
// distinct (they collide under a bare-name merge).
func MergeFnSchemes(order []string, infos map[string]*Info) map[string]*types.Scheme {
	out := map[string]*types.Scheme{}
	for _, stem := range order {
		in := infos[stem]
		if in == nil {
			continue
		}
		for name, sch := range in.FnScheme {
			out[FnSchemeKey(stem, name)] = sch
		}
	}
	return out
}

// resolveValueReexports folds each file's value re-exports (`pub using f = sib::item`)
// into that file's interface, now that every sibling interface exists. The re-exported
// name joins the file's Funcs with the target function's scheme, so the package
// interface — assembled from these per-file interfaces — exposes it like any exported
// function (and codegen emits the forwarding `var`).
func resolveValueReexports(stems []string, files map[string]*ast.Module, ifaces map[string]*ModuleIface) {
	for _, stem := range stems {
		f := files[stem]
		if f == nil {
			continue
		}
		for _, d := range f.Decls {
			u, ok := d.(*ast.UsingDecl)
			if !ok || u.Value == nil {
				continue
			}
			if sch := reexportSchemeFromIfaces(u.Value, stem, ifaces); sch != nil {
				ifaces[stem].Funcs[u.Name] = sch
			}
		}
	}
}

// resolveTypeReexports promotes each `package.rei` type re-export `pub using T =
// sib::T` from the opaque alias `exportedIface` recorded in pass 1 to the
// sibling's full record/ADT/interface definition (and its methods), keyed by the
// external name T. This is what makes a re-exported type structurally usable by
// an importer (construct/destructure), per MODULES.md §6.2 — the type analogue of
// resolveValueReexports. A parameterized or structural `using` (e.g.
// `using Parser<a> = fn(…)`) is a genuine transparent alias and is left untouched.
func resolveTypeReexports(files map[string]*ast.Module, ifaces map[string]*ModuleIface) {
	pkg, root := files["package"], ifaces["package"]
	if pkg == nil || root == nil {
		return
	}
	for _, d := range pkg.Decls {
		u, ok := d.(*ast.UsingDecl)
		if !ok || u.Value != nil { // value re-export: resolveValueReexports
			continue
		}
		nt, ok := u.Type.(*ast.NamedType)
		if !ok || nt.Module == "" || len(nt.Args) > 0 {
			continue // not a bare `sib::T` — a real transparent alias
		}
		src := ifaces[nt.Module]
		if src == nil {
			continue // not a sibling file (a re-export of an imported package's type)
		}
		switch {
		case src.ADTs[nt.Name] != nil:
			root.ADTs[u.Name] = src.ADTs[nt.Name]
		case src.Records[nt.Name] != nil:
			root.Records[u.Name] = src.Records[nt.Name]
		case src.Interfaces[nt.Name] != nil:
			root.Interfaces[u.Name] = src.Interfaces[nt.Name]
		default:
			continue
		}
		if m := src.Methods[nt.Name]; m != nil { // a re-exported type carries its methods
			root.Methods[u.Name] = m
		}
		delete(root.Aliases, u.Name) // it was mis-filed as an alias in pass 1
	}
}

// reexportSchemeFromIfaces resolves a value re-export target — a sibling function
// (`sib::item`) or a same-file one (`item`) — to its scheme via the per-file
// interfaces. Returns nil if it does not name an exported function.
func reexportSchemeFromIfaces(e ast.Expr, stem string, ifaces map[string]*ModuleIface) *types.Scheme {
	switch e := e.(type) {
	case *ast.Ident:
		if iface := ifaces[stem]; iface != nil {
			return iface.Funcs[e.Name]
		}
	case *ast.FieldAccess:
		if id, ok := e.Recv.(*ast.Ident); ok {
			if iface := ifaces[id.Name]; iface != nil {
				return iface.Funcs[e.Name]
			}
		}
	}
	return nil
}
