package typecheck

import (
	"maps"
	"slices"

	"rei.dev/compiler/typing/types"
)

// Deep-copy of the published type definitions (M2). The prelude's *adtDef and a
// module's exported interface (*adtDef / *recordDef / *ifaceDef / *aliasDef) are
// produced once and consumed by many checkers — the prelude via a process-wide
// sync.Once, a dependency's interface via every importer (and, with the LSP,
// concurrently). Sharing the *pointers* makes one checker's view of a definition
// alias another's: a future mutation of a "borrowed" def (e.g. recordDerives, or
// any later pass that appends a variant/method) would silently corrupt every
// other consumer, and concurrent readers race a concurrent writer.
//
// These helpers give each consumer its own private, structurally-identical copy.
// Every type that mentions the definition's own parameters is rewritten through a
// fresh-Var substitution so parameter *identity* — on which paramSubVars and the
// variant/field/method bodies rely — is preserved within the copy (a renamed
// param still threads consistently through everything that referenced it), while
// no pointer is shared with the source. The copies are read-only by contract;
// cloning on the surface/import boundary is what makes that contract enforceable
// rather than true only by luck.

// cloneADT returns a deep copy of a (see cloneADTSub; the substitution is
// discarded when no co-owned methods need it).
func cloneADT(a *adtDef) *adtDef {
	out, _ := cloneADTSub(a)
	return out
}

// cloneADTSub returns a deep copy of a, with fresh parameter Vars threaded
// through every variant field type, the per-parameter bounds, and the derives
// set, plus the old→new parameter substitution. A type's methods reference these
// same parameters (paramSubVars relies on the identity), so a caller cloning the
// methods of this owner MUST thread the returned substitution through them, or the
// renamed params would not line up with the method signatures.
func cloneADTSub(a *adtDef) (*adtDef, map[*types.Var]types.Type) {
	if a == nil {
		return nil, nil
	}
	params, sub := freshParams(a.params)
	out := &adtDef{
		name:        a.name,
		params:      params,
		paramBounds: cloneBounds(a.paramBounds, sub),
		derives:     cloneCaps(a.derives),
	}
	for _, v := range a.variants {
		out.variants = append(out.variants, &variantDef{
			name:       v.name,
			fields:     substTypes(v.fields, sub),
			fieldNames: cloneStrings(v.fieldNames),
			isRecord:   v.isRecord,
		})
	}
	return out, sub
}

// cloneRecordSub returns a deep copy of r, with fresh parameter Vars threaded
// through every field type and the per-parameter bounds, plus the old→new
// parameter substitution to thread through this type's co-owned methods.
func cloneRecordSub(r *recordDef) (*recordDef, map[*types.Var]types.Type) {
	if r == nil {
		return nil, nil
	}
	params, sub := freshParams(r.params)
	out := &recordDef{
		name:        r.name,
		params:      params,
		paramBounds: cloneBounds(r.paramBounds, sub),
		derives:     cloneCaps(r.derives),
	}
	for _, f := range r.fields {
		out.fields = append(out.fields, fieldDef{name: f.name, typ: types.Substitute(f.typ, sub)})
	}
	return out, sub
}

// cloneIface returns a deep copy of d, with fresh parameter Vars threaded through
// every embed and method signature.
func cloneIface(d *ifaceDef) *ifaceDef {
	if d == nil {
		return nil
	}
	params, sub := freshParams(d.params)
	out := &ifaceDef{name: d.name, params: params}
	for _, e := range d.embeds {
		out.embeds = append(out.embeds, types.Substitute(e, sub).(*types.Con))
	}
	for _, m := range d.methods {
		out.methods = append(out.methods, cloneMethod(m, sub))
	}
	return out
}

// cloneMethods returns a deep copy of an exported type's method set. Methods are
// keyed by the (already-renamed) owner's parameters, so the same substitution is
// threaded through their signatures.
func cloneMethods(ms map[string]*methodInfo, sub map[*types.Var]types.Type) map[string]*methodInfo {
	if ms == nil {
		return nil
	}
	out := make(map[string]*methodInfo, len(ms))
	for name, m := range ms {
		out[name] = cloneMethod(m, sub)
	}
	return out
}

func cloneMethod(m *methodInfo, sub map[*types.Var]types.Type) *methodInfo {
	return &methodInfo{
		name:   m.name,
		recv:   m.recv,
		params: substTypes(m.params, sub),
		result: types.Substitute(m.result, sub),
	}
}

// cloneAlias returns a deep copy of an alias, with fresh parameter Vars threaded
// through its resolved target.
func cloneAlias(a *aliasDef) *aliasDef {
	if a == nil {
		return nil
	}
	params, sub := freshParams(a.params)
	return &aliasDef{params: params, target: types.Substitute(a.target, sub)}
}

// freshParams returns fresh Vars for params (preserving names) and the
// substitution mapping each original Var to its copy, so every type referencing
// the originals is rewritten to the copies. A nil/empty params yields an empty
// (non-nil) substitution, which Substitute treats as the identity.
func freshParams(params []*types.Var) ([]*types.Var, map[*types.Var]types.Type) {
	out := make([]*types.Var, len(params))
	sub := make(map[*types.Var]types.Type, len(params))
	for i, v := range params {
		nv := &types.Var{Name: v.Name}
		out[i] = nv
		sub[v] = nv
	}
	return out, sub
}

func cloneBounds(pb [][]*types.Con, sub map[*types.Var]types.Type) [][]*types.Con {
	if pb == nil {
		return nil
	}
	out := make([][]*types.Con, len(pb))
	for i, caps := range pb {
		if caps == nil {
			continue
		}
		out[i] = make([]*types.Con, len(caps))
		for j, cc := range caps {
			out[i][j] = types.Substitute(cc, sub).(*types.Con)
		}
	}
	return out
}

func cloneCaps(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s)
}
