package typecheck

import (
	"rei.dev/compiler/ir/iface"
	irtypes "rei.dev/compiler/ir/types"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

// Consuming a module interface. Two things happen on the way in, and one importer does
// both in a single pass:
//
//   - Interning. A published parameter is a name; the checker's is a *types.Var with
//     identity, because instantiation and substitution compare pointers. Each imported
//     declaration therefore gets its own scope, in which a name always resolves to the
//     same fresh Var. Since every import allocates, an importing checker automatically
//     owns private definitions — the deep-copying the old shared-struct model needed
//     before it could qualify anything is gone.
//   - Qualification. A dependency's references to its own types are bare (`Shape`); the
//     importer registers them under the Go-qualified names it will emit (`geom.Shape`).
//
// An owner type and its methods are imported through the *same* importer, so a method
// signature mentioning the owner's parameter resolves to the owner's binder.

// importer converts published types into this checker's own, interning parameters and
// qualifying the dependency's local type names.
type importer struct {
	vars  map[string]*types.Var // name -> the binder this scope interns it to
	local map[string]bool       // the dependency's own exported type names
	pkg   string                // its Go selector
}

func newImporter(local map[string]bool, pkg string) *importer {
	return &importer{vars: map[string]*types.Var{}, local: local, pkg: pkg}
}

// bind interns a name, returning the one Var this scope uses for it.
func (im *importer) bind(name string) *types.Var {
	if v, ok := im.vars[name]; ok {
		return v
	}
	v := &types.Var{Name: name}
	im.vars[name] = v
	return v
}

func (im *importer) typ(t irtypes.Type) types.Type {
	switch t := t.(type) {
	case *irtypes.Con:
		name := t.Name
		if im.local[name] {
			name = im.pkg + "." + name
		}
		if len(t.Args) == 0 {
			if base, ok := types.LookupBase(name); ok {
				return base
			}
			return &types.Con{Name: name}
		}
		return &types.Con{Name: name, Args: im.types(t.Args)}
	case *irtypes.Var:
		return im.bind(t.Name)
	case *irtypes.Fn:
		return &types.Fn{Params: im.types(t.Params), Result: im.typ(t.Result)}
	case *irtypes.Ref:
		return &types.Ref{Mut: t.Mut, Elem: im.typ(t.Elem)}
	case *irtypes.Tuple:
		return &types.Tuple{Elems: im.types(t.Elems)}
	default:
		return types.Unit
	}
}

func (im *importer) types(ts []irtypes.Type) []types.Type {
	if len(ts) == 0 {
		return nil
	}
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = im.typ(t)
	}
	return out
}

func (im *importer) cons(cs []*irtypes.Con) []*types.Con {
	if len(cs) == 0 {
		return nil
	}
	out := make([]*types.Con, 0, len(cs))
	for _, c := range cs {
		if q, ok := im.typ(c).(*types.Con); ok {
			out = append(out, q)
		}
	}
	return out
}

// params interns a parameter list, returning the binders and their bounds indexed by
// position. The binders are interned first, so a bound that mentions a sibling
// parameter resolves to that parameter's Var rather than a new one.
func (im *importer) params(ps []iface.Param) ([]*types.Var, [][]*types.Con) {
	if len(ps) == 0 {
		return nil, nil
	}
	vars := make([]*types.Var, len(ps))
	for i, p := range ps {
		vars[i] = im.bind(p.Name)
	}
	var bounds [][]*types.Con
	for _, p := range ps {
		bounds = append(bounds, im.cons(p.Bounds))
	}
	return vars, bounds
}

func (im *importer) scheme(s *iface.Scheme) *types.Scheme {
	vars, bounds := im.params(s.Params)
	out := &types.Scheme{Vars: vars, Type: im.typ(s.Type)}
	for i, v := range vars {
		if len(bounds[i]) > 0 {
			if out.Bounds == nil {
				out.Bounds = map[*types.Var][]*types.Con{}
			}
			out.Bounds[v] = bounds[i]
		}
	}
	return out
}

func (im *importer) adt(name string, a *iface.ADT) *adtDef {
	vars, bounds := im.params(a.Params)
	out := &adtDef{name: name, params: vars, paramBounds: bounds, derives: a.Derives}
	for _, v := range a.Variants {
		out.variants = append(out.variants, &variantDef{
			name:       v.Name,
			fields:     im.types(v.Fields),
			fieldNames: v.FieldNames,
			isRecord:   v.IsRecord,
		})
	}
	return out
}

func (im *importer) record(name string, r *iface.Record) *recordDef {
	vars, bounds := im.params(r.Params)
	out := &recordDef{name: name, params: vars, paramBounds: bounds, derives: r.Derives}
	for _, f := range r.Fields {
		out.fields = append(out.fields, fieldDef{name: f.Name, typ: im.typ(f.Type)})
	}
	return out
}

func (im *importer) iface(name string, d *iface.Interface) *ifaceDef {
	vars, _ := im.params(d.Params)
	out := &ifaceDef{name: name, params: vars, embeds: im.cons(d.Embeds)}
	for _, m := range d.Methods {
		out.methods = append(out.methods, im.method(m))
	}
	return out
}

func (im *importer) methods(ms map[string]*iface.Method) map[string]*methodInfo {
	out := make(map[string]*methodInfo, len(ms))
	for name, m := range ms {
		out[name] = im.method(m)
	}
	return out
}

func (im *importer) method(m *iface.Method) *methodInfo {
	return &methodInfo{
		name:   m.Name,
		recv:   importRecv(m.Recv),
		params: im.types(m.Params),
		result: im.typ(m.Result),
	}
}

func (im *importer) alias(a *iface.Alias) *aliasDef {
	vars, _ := im.params(a.Params)
	return &aliasDef{params: vars, target: im.typ(a.Target)}
}

func importRecv(r iface.Receiver) ast.Receiver {
	switch r {
	case iface.RecvValue:
		return ast.RecvValue
	case iface.RecvRef:
		return ast.RecvRef
	case iface.RecvRefMut:
		return ast.RecvRefMut
	default:
		return ast.RecvNone
	}
}
