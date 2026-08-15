package typecheck

import (
	"rei.dev/compiler/typing/types"
	irtypes "rei.dev/ir/core/types"
	"rei.dev/ir/iface"
	"rei.dev/ir/surface"
)

// Publishing a module interface (MODULES.md §8). The checker's definition tables are
// mutable and their type parameters have pointer identity; iface.Module is a finished
// value whose parameters are named. Converting is therefore what used to be done by
// deep-copying: the published surface is read-only because it is a different
// representation, not because a clone was taken.

// exportedIface gathers a checked module's entire `pub` surface — functions, sum and
// record types with their parameter bounds and derived capabilities, interfaces, and
// the methods defined on exported types — into its interface. The Go binding fields
// are filled by the driver after checking.
func (c *checker) exportedIface(m *surface.Module) *iface.Module {
	out := iface.New()
	exported := map[string]bool{} // exported sum/record type names, to gate their methods
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *surface.FnDecl:
			if d.Pub {
				if sch, ok := c.sigma[d.Name]; ok {
					out.Funcs[d.Name] = exportScheme(sch)
				}
			}
		case *surface.TypeDecl:
			if d.Pub {
				if a, ok := c.adts[d.Name]; ok {
					out.ADTs[d.Name] = exportADT(a)
					exported[d.Name] = true
				}
				if r, ok := c.records[d.Name]; ok {
					out.Records[d.Name] = exportRecord(r)
					exported[d.Name] = true
				}
			}
		case *surface.InterfaceDecl:
			if d.Pub {
				if def, ok := c.ifaces[d.Name]; ok {
					out.Interfaces[d.Name] = exportInterface(def)
				}
			}
		case *surface.UsingDecl:
			if d.Pub {
				if d.Value != nil {
					if sch, ok := c.sigma[d.Name]; ok {
						out.Funcs[d.Name] = exportScheme(sch) // a value re-export joins the API as a function
					}
				} else if a, ok := c.aliases[d.Name]; ok && a.target != nil {
					out.Aliases[d.Name] = &iface.Alias{Params: exportParams(a.params, nil), Target: exportType(a.target)}
				}
			}
		}
	}
	// Methods of exported types are part of the surface (`value.method(…)` and
	// structural satisfaction). A method on a non-exported type is unreachable across
	// the boundary, since the receiver type cannot be named.
	for owner, ms := range c.methods {
		if exported[owner] {
			out.Methods[owner] = exportMethods(ms)
		}
	}
	// Record the rei modules this one depends on (by Go import path), so a consumer can
	// transitively load their interfaces and inspect a type this module's API exposes
	// from one of them — matching Go and Rust, where a transitively-referenced type is
	// usable, just not nameable without its own import.
	depPaths := map[string]bool{}
	for _, dep := range c.reiModules {
		if dep.GoImportPath != "" {
			depPaths[dep.GoImportPath] = true
		}
	}
	out.Deps = sortedMapKeys(depPaths)
	return out
}

// exportType converts a checked type for publication. A public signature is always
// solved by this point; an unsolved part would have been reported already, and Unit
// keeps the interface well-formed rather than nil.
func exportType(t types.Type) irtypes.Type {
	s, ok := types.Solved(t)
	if !ok {
		return irtypes.Unit
	}
	return s
}

func exportTypes(ts []types.Type) []irtypes.Type {
	out := make([]irtypes.Type, len(ts))
	for i, t := range ts {
		out[i] = exportType(t)
	}
	return out
}

func exportCons(cs []*types.Con) []*irtypes.Con {
	if len(cs) == 0 {
		return nil
	}
	out := make([]*irtypes.Con, 0, len(cs))
	for _, c := range cs {
		if s, ok := types.SolvedCon(c); ok {
			out = append(out, s)
		}
	}
	return out
}

// exportParams pairs each parameter with its bounds. bounds is indexed by parameter
// position (a declaration's `where` clause); a nil bounds means unbounded.
func exportParams(vars []*types.Var, bounds [][]*types.Con) []iface.Param {
	if len(vars) == 0 {
		return nil
	}
	out := make([]iface.Param, len(vars))
	for i, v := range vars {
		out[i] = iface.Param{Name: v.Name}
		if i < len(bounds) {
			out[i].Bounds = exportCons(bounds[i])
		}
	}
	return out
}

// exportScheme converts a signature. A scheme's bounds are keyed by variable pointer,
// so they are looked up per binder and re-attached by name.
func exportScheme(sch *types.Scheme) *iface.Scheme {
	params := make([]iface.Param, len(sch.Vars))
	for i, v := range sch.Vars {
		params[i] = iface.Param{Name: v.Name, Bounds: exportCons(sch.Bounds[v])}
	}
	if len(params) == 0 {
		params = nil
	}
	return &iface.Scheme{Params: params, Type: exportType(sch.Type)}
}

func exportADT(a *adtDef) *iface.ADT {
	out := &iface.ADT{Name: a.name, Params: exportParams(a.params, a.paramBounds), Derives: cloneCaps(a.derives)}
	for _, v := range a.variants {
		out.Variants = append(out.Variants, iface.Variant{
			Name:       v.name,
			Fields:     exportTypes(v.fields),
			FieldNames: cloneStrings(v.fieldNames),
			IsRecord:   v.isRecord,
		})
	}
	return out
}

func exportRecord(r *recordDef) *iface.Record {
	out := &iface.Record{Name: r.name, Params: exportParams(r.params, r.paramBounds), Derives: cloneCaps(r.derives)}
	for _, f := range r.fields {
		out.Fields = append(out.Fields, iface.Field{Name: f.name, Type: exportType(f.typ)})
	}
	return out
}

func exportInterface(d *ifaceDef) *iface.Interface {
	out := &iface.Interface{Name: d.name, Params: exportParams(d.params, nil), Embeds: exportCons(d.embeds)}
	for _, m := range d.methods {
		out.Methods = append(out.Methods, exportMethod(m))
	}
	return out
}

func exportMethods(ms map[string]*methodInfo) map[string]*iface.Method {
	out := make(map[string]*iface.Method, len(ms))
	for name, m := range ms {
		out[name] = exportMethod(m)
	}
	return out
}

func exportMethod(m *methodInfo) *iface.Method {
	return &iface.Method{
		Name:   m.name,
		Recv:   exportRecv(m.recv),
		Params: exportTypes(m.params),
		Result: exportType(m.result),
	}
}

func exportRecv(r surface.Receiver) iface.Receiver {
	switch r {
	case surface.RecvValue:
		return iface.RecvValue
	case surface.RecvRef:
		return iface.RecvRef
	case surface.RecvRefMut:
		return iface.RecvRefMut
	default:
		return iface.RecvNone
	}
}
