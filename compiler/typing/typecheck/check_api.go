package typecheck

import (
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/ir/iface"
	"rei.dev/compiler/syntax/ast"
)

// CheckedFile is the checker's per-file output that the elaborator lowers to
// core: the resolved model (Resolver) and the elaboration side-table (Info). It
// is the sole contract across the typecheck→elaborate boundary — the elaborator
// reads the checker only through these two, never its internals.
type CheckedFile struct {
	R    Resolver
	Info *Info
}

// CheckFile runs the full single-file check pipeline (imports, Σ-collection,
// constraint/derive validation, body check) and returns the resolved model for
// elaboration. prelude registers the built-in Option/Result (off for the stdlib
// module that defines them); cfg supplies the FFI import directory + loader.
func CheckFile(m *ast.Module, reiDeps map[string]*iface.Module, cfg LoadConfig, prelude bool) (*CheckedFile, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.dir, c.loader = cfg.Dir, cfg.Loader
	if prelude {
		c.registerPrelude()
	}
	c.loadImports(m)
	c.collect(m)
	c.validateConstraints()
	c.validateDerives(m)
	c.check(m)
	return &CheckedFile{R: c, Info: c.info}, bag
}

// CheckedPackage is the checker's whole-package output for elaboration: the
// per-file resolved models (in stem order), the importer-facing package
// interface (→ .d.rei), and the facade external set (MODULES.md §6 — the single
// source of truth for each declaration's Go export level, which the elaborator
// reads rather than re-deriving from a raw `pub` flag).
type CheckedPackage struct {
	Stems    []string
	Files    map[string]*CheckedFile
	Iface    *iface.Module
	External map[string]bool
}

// CheckPackage runs the two-pass, sibling-aware check across all `.rei` files of
// a directory and returns each file's resolved model plus the package interface
// and facade set. Pass 1 computes each file's exported interface (siblings not
// yet surfaced) and resolves re-exports; pass 2 checks each file's bodies with
// its siblings surfaced. The elaborator lifts each file from the result.
func CheckPackage(files map[string]*ast.Module, externalDeps map[string]*iface.Module, cfg LoadConfig) (*CheckedPackage, *diag.Bag) {
	bag := &diag.Bag{}
	stems := sortedMapKeys(files)
	siblingSet := make(map[string]bool, len(files))
	for s := range files {
		siblingSet[s] = true
	}

	// Pass 1 — each file's interface (siblings not yet surfaced).
	ifaces := make(map[string]*iface.Module, len(files))
	for _, stem := range stems {
		c := newChecker(&diag.Bag{}, externalDeps)
		c.dir, c.loader, c.siblings = cfg.Dir, cfg.Loader, siblingSet
		c.registerPrelude()
		c.loadImports(files[stem])
		c.collect(files[stem])
		iface := c.exportedIface(files[stem])
		iface.GoPkgName, iface.SamePackage = stem, true
		ifaces[stem] = iface
	}
	resolveValueReexports(stems, files, ifaces)
	resolveTypeReexports(files, ifaces)
	pkgIface, external := packageInterface(ifaces)

	// Pass 2 — check each file's bodies with siblings surfaced.
	checked := &CheckedPackage{Stems: stems, Files: make(map[string]*CheckedFile, len(files)), Iface: pkgIface, External: external}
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
		checked.Files[stem] = &CheckedFile{R: c, Info: c.info}
	}
	return checked, bag
}
