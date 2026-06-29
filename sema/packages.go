package sema

import (
	"maps"

	"rei.dev/shared/diag"
	"rei.dev/syntax/ast"
)

// CheckPackage checks a package — all the `.rei` files of one directory — as a
// single Go package with per-file namespaces (MODULES.md §3–§4). Each file's `pub`
// surface is visible to its siblings as `stem::item`; file-private declarations
// stay local; the whole directory emits one Go package. `files` maps each file's
// stem (its base name without `.rei`) to its parsed module; `externalDeps` are
// cross-package dependency interfaces keyed by import path. It returns each file's
// checked Info (by stem), the package's external interface, and merged diagnostics.
//
// Checking is two-pass so sibling files may reference one another freely, including
// mutual recursion (there is no intra-package import order): pass 1 computes every
// file's interface (sibling type references resolve leniently to nominal Cons via
// resolveType/c.siblings), then pass 2 checks each file's bodies with all siblings
// surfaced under their stems.
func CheckPackage(files map[string]*ast.Module, externalDeps map[string]*ModuleIface, cfg LoadConfig) (map[string]*Info, *ModuleIface, *diag.Bag) {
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

	return infos, packageInterface(stems, ifaces), bag
}

// packageInterface assembles a package's external interface — what another package
// importing it sees (MODULES.md §6). When the package contains a `package.rei`, that
// file is the package root and *its* `pub` surface (its own declarations plus
// `pub using` re-exports) is the external interface: a `pub` in a regular file is
// then **package-internal** — visible to its siblings as `stem::item`, but not to
// other packages. Without a `package.rei`, every file's `pub` is external (the
// Go-consistent default).
func packageInterface(stems []string, ifaces map[string]*ModuleIface) *ModuleIface {
	if root, ok := ifaces["package"]; ok {
		out := newModuleIface()
		maps.Copy(out.Funcs, root.Funcs)
		maps.Copy(out.ADTs, root.ADTs)
		maps.Copy(out.Records, root.Records)
		maps.Copy(out.Interfaces, root.Interfaces)
		maps.Copy(out.Aliases, root.Aliases)
		maps.Copy(out.Methods, root.Methods)
		out.Deps = append([]string(nil), root.Deps...)
		return out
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
	}
	out.Deps = sortedMapKeys(depSet)
	return out
}
