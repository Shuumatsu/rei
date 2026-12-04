package typecheck

import (
	"maps"

	"rei.dev/iface"
	"rei.dev/surface"
	"rei.dev/types"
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
func packageInterface(ifaces map[string]*iface.Module) (*iface.Module, map[string]bool) {
	external := map[string]bool{}
	out := iface.New()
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
func resolveValueReexports(stems []string, files map[string]*surface.Module, ifaces map[string]*iface.Module) {
	for _, stem := range stems {
		f := files[stem]
		if f == nil {
			continue
		}
		for _, d := range f.Decls {
			u, ok := d.(*surface.UsingDecl)
			if !ok || u.Value == nil {
				continue
			}
			if sch := reexportSchemeFromIfaces(u.Value, stem, ifaces); sch != nil {
				ifaces[stem].Funcs[u.Name] = sch
			}
		}
	}
}

func resolveTypeReexports(files map[string]*surface.Module, ifaces map[string]*iface.Module) {
	pkg, root := files["package"], ifaces["package"]
	if pkg == nil || root == nil {
		return
	}
	sibToRoot := map[string]string{}
	for _, d := range pkg.Decls {
		u, ok := d.(*surface.UsingDecl)
		if !ok || u.Value != nil {
			continue
		}
		nt, ok := u.Type.(*surface.NamedType)
		if !ok || nt.Module == "" || len(nt.Args) > 0 {
			continue
		}
		src := ifaces[nt.Module]
		if src == nil {
			continue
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
		sibToRoot[nt.Module+"."+nt.Name] = u.Name
		if m := src.Methods[nt.Name]; m != nil {
			root.Methods[u.Name] = m
		}
		delete(root.Aliases, u.Name)
	}
	if len(sibToRoot) > 0 {
		rewriteIfaceSiblingTypes(root, sibToRoot)
	}
}

func rewriteIfaceSiblingTypes(m *iface.Module, sibToRoot map[string]string) {
	rw := func(t types.Type) types.Type { return rewriteTypeCon(t, sibToRoot) }
	rwCons := func(cs []*types.Con) []*types.Con {
		for i, c := range cs {
			if rc, ok := rw(c).(*types.Con); ok {
				cs[i] = rc
			}
		}
		return cs
	}
	rwParams := func(ps []iface.Param) {
		for i := range ps {
			ps[i].Bounds = rwCons(ps[i].Bounds)
		}
	}
	for _, a := range m.ADTs {
		rwParams(a.Params)
		for i := range a.Variants {
			for j, f := range a.Variants[i].Fields {
				a.Variants[i].Fields[j] = rw(f)
			}
		}
	}
	for _, r := range m.Records {
		rwParams(r.Params)
		for i := range r.Fields {
			r.Fields[i].Type = rw(r.Fields[i].Type)
		}
	}
	for _, d := range m.Interfaces {
		rwParams(d.Params)
		d.Embeds = rwCons(d.Embeds)
		for _, meth := range d.Methods {
			for i, p := range meth.Params {
				meth.Params[i] = rw(p)
			}
			meth.Result = rw(meth.Result)
		}
	}
	for _, al := range m.Aliases {
		rwParams(al.Params)
		al.Target = rw(al.Target)
	}
	for _, sch := range m.Funcs {
		rwParams(sch.Params)
		sch.Type = rw(sch.Type)
	}
	for _, ms := range m.Methods {
		for _, meth := range ms {
			for i, p := range meth.Params {
				meth.Params[i] = rw(p)
			}
			meth.Result = rw(meth.Result)
		}
	}
}

func rewriteTypeCon(t types.Type, sibToRoot map[string]string) types.Type {
	switch t := t.(type) {
	case *types.Con:
		name := t.Name
		if r, ok := sibToRoot[name]; ok {
			name = r
		}
		if len(t.Args) == 0 {
			if name == t.Name {
				return t
			}
			return &types.Con{Name: name}
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = rewriteTypeCon(a, sibToRoot)
		}
		return &types.Con{Name: name, Args: args}
	case *types.Fn:
		ps := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			ps[i] = rewriteTypeCon(p, sibToRoot)
		}
		return &types.Fn{Params: ps, Result: rewriteTypeCon(t.Result, sibToRoot)}
	case *types.Ref:
		return &types.Ref{Mut: t.Mut, Elem: rewriteTypeCon(t.Elem, sibToRoot)}
	case *types.Tuple:
		es := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = rewriteTypeCon(e, sibToRoot)
		}
		return &types.Tuple{Elems: es}
	default:
		return t
	}
}

// reexportSchemeFromIfaces resolves a value re-export target — a sibling function
// (`sib::item`) or a same-file one (`item`) — to its scheme via the per-file
// interfaces. Returns nil if it does not name an exported function.
func reexportSchemeFromIfaces(e surface.Expr, stem string, ifaces map[string]*iface.Module) *iface.Scheme {
	switch e := e.(type) {
	case *surface.Ident:
		if sib := ifaces[stem]; sib != nil {
			return sib.Funcs[e.Name]
		}
	case *surface.FieldAccess:
		if id, ok := e.Recv.(*surface.Ident); ok {
			if sib := ifaces[id.Name]; sib != nil {
				return sib.Funcs[e.Name]
			}
		}
	}
	return nil
}
