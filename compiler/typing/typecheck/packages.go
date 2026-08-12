package typecheck

import (
	"maps"

	"rei.dev/compiler/syntax/ast"
	types "rei.dev/compiler/typing/types"
)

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
