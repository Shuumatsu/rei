package typecheck

import (
	"rei.dev/compiler/base/diag"
	"rei.dev/iface"
	"rei.dev/surface"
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
func CheckFile(m *surface.Module, reiDeps map[string]*iface.Module, cfg LoadConfig, prelude bool) (*CheckedFile, *diag.Bag) {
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
	Bags     map[string]*diag.Bag
	Iface    *iface.Module
	External map[string]bool
}

func CheckPackage(files map[string]*surface.Module, externalDeps map[string]*iface.Module, cfg LoadConfig) (*CheckedPackage, *diag.Bag) {
	bag := &diag.Bag{}
	stems := sortedMapKeys(files)
	siblingSet := make(map[string]bool, len(files))
	for s := range files {
		siblingSet[s] = true
	}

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
	checked := &CheckedPackage{
		Stems: stems,
		Files: make(map[string]*CheckedFile, len(files)),
		Bags:  make(map[string]*diag.Bag, len(files)),
	}
	for _, stem := range stems {
		fbag := &diag.Bag{}
		c := newChecker(fbag, externalDeps)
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
		iface := c.exportedIface(files[stem])
		iface.GoPkgName, iface.SamePackage = stem, true
		ifaces[stem] = iface
		checked.Files[stem] = &CheckedFile{R: c, Info: c.info}
		checked.Bags[stem] = fbag
		bag.Merge(fbag)
	}
	resolveValueReexports(stems, files, ifaces)
	resolveTypeReexports(files, ifaces)
	pkgIface, external := packageInterface(ifaces)
	checked.Iface = pkgIface
	checked.External = external
	return checked, bag
}
