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

	iface, external := packageInterface(stems, ifaces)
	return infos, iface, external, bag
}

// packageInterface assembles a package's external interface — what another package
// importing it sees (MODULES.md §6) — and the set of `(file, name)` pairs that
// constitute it (keyed "stem\x00name"). The interface drives cross-package import
// resolution; the external set is the single source codegen consults to decide each
// declaration's Go export level (an external name is exported in Go; a
// package-internal/file-private one is not), so the facade rule lives in exactly one
// place. When the package contains a `package.rei`, that file is the package root and
// *its* `pub` surface is the external interface: a `pub` in a regular file is then
// **package-internal** — visible to its siblings as `stem::item`, but not to other
// packages. Without a `package.rei`, every file's `pub` is external (the
// Go-consistent default).
func packageInterface(stems []string, ifaces map[string]*ModuleIface) (*ModuleIface, map[string]bool) {
	external := map[string]bool{}
	mark := func(stem string, f *ModuleIface) {
		for n := range f.Funcs {
			external[stem+"\x00"+n] = true
		}
		for n := range f.ADTs {
			external[stem+"\x00"+n] = true
		}
		for n := range f.Records {
			external[stem+"\x00"+n] = true
		}
		for n := range f.Aliases {
			external[stem+"\x00"+n] = true
		}
		for n := range f.Interfaces {
			external[stem+"\x00"+n] = true
		}
	}
	if root, ok := ifaces["package"]; ok {
		out := newModuleIface()
		maps.Copy(out.Funcs, root.Funcs)
		maps.Copy(out.ADTs, root.ADTs)
		maps.Copy(out.Records, root.Records)
		maps.Copy(out.Interfaces, root.Interfaces)
		maps.Copy(out.Aliases, root.Aliases)
		maps.Copy(out.Methods, root.Methods)
		out.Deps = append([]string(nil), root.Deps...)
		mark("package", root)
		return out, external
	}
	out := newModuleIface()
	depSet := map[string]bool{}
	for _, stem := range stems {
		f := ifaces[stem]
		maps.Copy(out.Funcs, f.Funcs)
		maps.Copy(out.ADTs, f.ADTs)
		maps.Copy(out.Records, f.Records)
		maps.Copy(out.Interfaces, f.Interfaces)
		maps.Copy(out.Aliases, f.Aliases)
		maps.Copy(out.Methods, f.Methods)
		for _, d := range f.Deps {
			depSet[d] = true // a consumer needs the union so transitive types resolve
		}
		mark(stem, f)
	}
	out.Deps = sortedMapKeys(depSet)
	return out, external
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
