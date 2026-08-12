package typecheck

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

// .d.rei is the serialized public interface of a compiled rei module — the
// rei-type interchange format (M-C). It lets a downstream project type-check
// against a dependency without recompiling its source: a rei library ships a
// `.d.rei` (emitted by the build) next to its compiled Go, and a consumer loads
// it to recover the rei-level types the compiled Go can't express.
//
// The codec is a pure, total isomorphism over *ModuleIface: EmitDRei serializes
// the whole canonical interface (functions with their bounds, sum/record types
// with parameter bounds and derived capabilities, interfaces, and the methods on
// exported types) and LoadDRei reconstructs an equal interface, with
// `decode ∘ encode = identity` (TestDReiRoundTrip). Because the serialized and
// in-memory interfaces are the same value, an external dependency loaded from
// `.d.rei` type-checks exactly like an in-process sibling — there is no second,
// lossy projection that can drift.
//
// The format is a small S-expression (rendered one form per line, but the reader
// is whitespace- and comment-tolerant). Every encode/decode pair below is a pure
// function over the S-expression data model — no checker state — so the codec is
// reusable and testable in isolation.

// ---------------------------------------------------------------------------
// Top level
// ---------------------------------------------------------------------------

// EmitDRei serializes a module interface to `.d.rei` text. It returns an error
// only if the interface contains a type that cannot be represented (an unsolved
// metavariable) — which a well-formed public interface never does.
func EmitDRei(iface *ModuleIface) (string, error) {
	forms, err := encodeIface(iface)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range forms {
		b.WriteString(render(f))
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// LoadDRei parses `.d.rei` text into a module interface. Malformed input yields a
// descriptive error rather than a panic.
func LoadDRei(text string) (*ModuleIface, error) {
	forms, err := parseForms(text)
	if err != nil {
		return nil, err
	}
	iface := newModuleIface()
	var impls []*sexprList // decoded after types, so a method resolves the owner's params
	for _, f := range forms {
		l, err := asList(f)
		if err != nil {
			return nil, err
		}
		head, err := l.head()
		if err != nil {
			return nil, err
		}
		switch head {
		case "module":
			ip, err := l.atomAt(1)
			if err != nil {
				return nil, err
			}
			pk, err := l.atomAt(2)
			if err != nil {
				return nil, err
			}
			iface.GoImportPath, iface.GoPkgName = unquote(ip), unquote(pk)
		case "dep":
			path, err := l.atomAt(1)
			if err != nil {
				return nil, err
			}
			iface.Deps = append(iface.Deps, unquote(path))
		case "adt":
			a, err := decodeADT(l)
			if err != nil {
				return nil, err
			}
			iface.ADTs[a.name] = a
		case "record":
			r, err := decodeRecord(l)
			if err != nil {
				return nil, err
			}
			iface.Records[r.name] = r
		case "interface":
			d, err := decodeInterface(l)
			if err != nil {
				return nil, err
			}
			iface.Interfaces[d.name] = d
		case "alias":
			name, err := l.atomAt(1)
			if err != nil {
				return nil, err
			}
			paramsForm, err := l.listAt(2)
			if err != nil {
				return nil, err
			}
			pnames, err := names(paramsForm)
			if err != nil {
				return nil, err
			}
			resolve, binders := newVarScope(pnames)
			targetForm, err := l.at(3)
			if err != nil {
				return nil, err
			}
			target, err := decodeType(targetForm, resolve)
			if err != nil {
				return nil, err
			}
			iface.Aliases[name] = &aliasDef{params: binders, target: target}
		case "fn":
			name, sch, err := decodeScheme(l)
			if err != nil {
				return nil, err
			}
			iface.Funcs[name] = sch
		case "impl":
			impls = append(impls, l)
		default:
			return nil, fmt.Errorf(".d.rei: unknown form %q", head)
		}
	}
	for _, l := range impls {
		if err := decodeImpl(l, iface); err != nil {
			return nil, err
		}
	}
	return iface, nil
}

// encodeIface renders an interface as an ordered list of top-level forms: the
// module header, then types, interfaces, functions, and impls — each group in a
// deterministic (sorted) order so the output is stable.
func encodeIface(iface *ModuleIface) ([]sexpr, error) {
	forms := []sexpr{sl(sa("module"), sq(iface.GoImportPath), sq(iface.GoPkgName))}
	for _, dep := range iface.Deps {
		forms = append(forms, sl(sa("dep"), sq(dep)))
	}
	for _, name := range sortedMapKeys(iface.ADTs) {
		f, err := encodeADT(iface.ADTs[name])
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
	for _, name := range sortedMapKeys(iface.Records) {
		f, err := encodeRecord(iface.Records[name])
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
	for _, name := range sortedMapKeys(iface.Interfaces) {
		f, err := encodeInterface(iface.Interfaces[name])
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
	for _, name := range sortedMapKeys(iface.Aliases) {
		ad := iface.Aliases[name]
		target, err := encodeType(ad.target)
		if err != nil {
			return nil, err
		}
		forms = append(forms, sl(sa("alias"), sa(name), varList(ad.params), target))
	}
	for _, name := range sortedMapKeys(iface.Funcs) {
		f, err := encodeScheme(name, iface.Funcs[name])
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
	for _, owner := range sortedMapKeys(iface.Methods) {
		f, err := encodeMethods(owner, iface.Methods[owner])
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
	return forms, nil
}

// ---------------------------------------------------------------------------
// Schemes (functions): (fn Name (v…) Type (bounds (v cap…)…)?)
// ---------------------------------------------------------------------------

func encodeScheme(name string, sch *types.Scheme) (sexpr, error) {
	body, err := encodeType(sch.Type)
	if err != nil {
		return nil, err
	}
	items := []sexpr{sa("fn"), sa(name), varList(sch.Vars), body}
	bounds, err := encodeBounds(sch.Vars, sch.Bounds)
	if err != nil {
		return nil, err
	}
	if bounds != nil {
		items = append(items, bounds)
	}
	return sl(items...), nil
}

func decodeScheme(l *sexprList) (string, *types.Scheme, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return "", nil, err
	}
	paramsForm, err := l.listAt(2)
	if err != nil {
		return "", nil, err
	}
	pnames, err := names(paramsForm)
	if err != nil {
		return "", nil, err
	}
	resolve, binders := newVarScope(pnames)
	bodyForm, err := l.at(3)
	if err != nil {
		return "", nil, err
	}
	body, err := decodeType(bodyForm, resolve)
	if err != nil {
		return "", nil, err
	}
	sch := &types.Scheme{Vars: binders, Type: body}
	if len(l.items) > 4 {
		bounds, err := decodeBounds(l.items[4], resolve)
		if err != nil {
			return "", nil, err
		}
		sch.Bounds = bounds
	}
	return name, sch, nil
}

// encodeBounds emits `(bounds (vName cap…)…)` for the variables that carry
// constraints, in binder order, or nil when there are none.
func encodeBounds(vars []*types.Var, bounds map[*types.Var][]*types.Con) (sexpr, error) {
	items := []sexpr{sa("bounds")}
	for _, v := range vars {
		caps := bounds[v]
		if len(caps) == 0 {
			continue
		}
		entry := []sexpr{sa(v.Name)}
		for _, c := range caps {
			s, err := encodeType(c)
			if err != nil {
				return nil, err
			}
			entry = append(entry, s)
		}
		items = append(items, sl(entry...))
	}
	if len(items) == 1 {
		return nil, nil
	}
	return sl(items...), nil
}

func decodeBounds(s sexpr, resolve varResolver) (map[*types.Var][]*types.Con, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	entries, err := l.tagged() // drops the "bounds" tag; errors on a truncated ()
	if err != nil {
		return nil, err
	}
	out := map[*types.Var][]*types.Con{}
	for _, e := range entries {
		el, err := asList(e)
		if err != nil {
			return nil, err
		}
		vname, err := el.atomAt(0)
		if err != nil {
			return nil, err
		}
		v := resolve(vname) // shares the binder pointer
		for _, capS := range el.items[1:] {
			c, err := decodeCon(capS, resolve)
			if err != nil {
				return nil, err
			}
			out[v] = append(out[v], c)
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Sum types: (adt Name (params) (parambounds …) (derives …) (variant …)…)
// ---------------------------------------------------------------------------

func encodeADT(a *adtDef) (sexpr, error) {
	pb, err := encodeParamBounds(a.paramBounds, len(a.params))
	if err != nil {
		return nil, err
	}
	items := []sexpr{sa("adt"), sa(a.name), varList(a.params), pb, encodeDerives(a.derives)}
	for _, v := range a.variants {
		ve, err := encodeVariant(v)
		if err != nil {
			return nil, err
		}
		items = append(items, ve)
	}
	return sl(items...), nil
}

func decodeADT(l *sexprList) (*adtDef, error) {
	name, resolve, binders, pb, derives, err := decodeTypeHeader(l)
	if err != nil {
		return nil, err
	}
	a := &adtDef{name: name, params: binders, paramBounds: pb, derives: derives}
	for _, vs := range l.items[5:] {
		vd, err := decodeVariant(vs, resolve)
		if err != nil {
			return nil, err
		}
		a.variants = append(a.variants, vd)
	}
	return a, nil
}

func encodeVariant(v *variantDef) (sexpr, error) {
	items := []sexpr{sa("variant"), sa(v.name)}
	if v.isRecord {
		rec := []sexpr{sa("record")}
		for i, f := range v.fields {
			ft, err := encodeType(f)
			if err != nil {
				return nil, err
			}
			rec = append(rec, sl(sa(v.fieldNames[i]), ft))
		}
		items = append(items, sl(rec...))
	} else {
		for _, f := range v.fields {
			ft, err := encodeType(f)
			if err != nil {
				return nil, err
			}
			items = append(items, ft)
		}
	}
	return sl(items...), nil
}

func decodeVariant(s sexpr, resolve varResolver) (*variantDef, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	name, err := l.atomAt(1)
	if err != nil {
		return nil, err
	}
	vd := &variantDef{name: name}
	rest := l.items[2:]
	if rec, ok := recordPayload(rest); ok {
		vd.isRecord = true
		for _, it := range rec {
			fl, err := asList(it) // (fieldname type)
			if err != nil {
				return nil, err
			}
			fname, err := fl.atomAt(0)
			if err != nil {
				return nil, err
			}
			ftForm, err := fl.at(1)
			if err != nil {
				return nil, err
			}
			ft, err := decodeType(ftForm, resolve)
			if err != nil {
				return nil, err
			}
			vd.fieldNames = append(vd.fieldNames, fname)
			vd.fields = append(vd.fields, ft)
		}
		return vd, nil
	}
	for _, ftForm := range rest {
		ft, err := decodeType(ftForm, resolve)
		if err != nil {
			return nil, err
		}
		vd.fields = append(vd.fields, ft)
		vd.fieldNames = append(vd.fieldNames, "")
	}
	return vd, nil
}

// recordPayload reports whether a variant payload is the record form
// `(record (field type)…)`, returning the field forms when so.
func recordPayload(rest []sexpr) ([]sexpr, bool) {
	if len(rest) != 1 {
		return nil, false
	}
	rl, ok := rest[0].(*sexprList)
	if !ok || len(rl.items) == 0 {
		return nil, false
	}
	if h, ok := rl.items[0].(*sexprAtom); !ok || h.text != "record" {
		return nil, false
	}
	return rl.items[1:], true
}

// ---------------------------------------------------------------------------
// Record types: (record Name (params) (parambounds …) (derives …) (field n T)…)
// ---------------------------------------------------------------------------

func encodeRecord(r *recordDef) (sexpr, error) {
	pb, err := encodeParamBounds(r.paramBounds, len(r.params))
	if err != nil {
		return nil, err
	}
	items := []sexpr{sa("record"), sa(r.name), varList(r.params), pb, encodeDerives(r.derives)}
	for _, f := range r.fields {
		ft, err := encodeType(f.typ)
		if err != nil {
			return nil, err
		}
		items = append(items, sl(sa("field"), sa(f.name), ft))
	}
	return sl(items...), nil
}

func decodeRecord(l *sexprList) (*recordDef, error) {
	name, resolve, binders, pb, derives, err := decodeTypeHeader(l)
	if err != nil {
		return nil, err
	}
	r := &recordDef{name: name, params: binders, paramBounds: pb, derives: derives}
	for _, fs := range l.items[5:] {
		fl, err := asList(fs) // (field name type)
		if err != nil {
			return nil, err
		}
		fname, err := fl.atomAt(1)
		if err != nil {
			return nil, err
		}
		ftForm, err := fl.at(2)
		if err != nil {
			return nil, err
		}
		ft, err := decodeType(ftForm, resolve)
		if err != nil {
			return nil, err
		}
		r.fields = append(r.fields, fieldDef{name: fname, typ: ft})
	}
	return r, nil
}

// decodeTypeHeader decodes the shared prefix of an `adt`/`record` form — name,
// parameters (interned into a fresh var scope), parameter bounds, and derived
// capabilities — returning the resolver so the caller can decode field/variant
// types that reference the parameters by the same pointers.
func decodeTypeHeader(l *sexprList) (name string, resolve varResolver, params []*types.Var, pb [][]*types.Con, derives map[string]bool, err error) {
	if name, err = l.atomAt(1); err != nil {
		return
	}
	paramsForm, err := l.listAt(2)
	if err != nil {
		return
	}
	pnames, err := names(paramsForm)
	if err != nil {
		return
	}
	resolve, params = newVarScope(pnames)
	pbForm, err := l.listAt(3)
	if err != nil {
		return
	}
	if pb, err = decodeParamBounds(pbForm, len(params), resolve); err != nil {
		return
	}
	derivesForm, err := l.listAt(4)
	if err != nil {
		return
	}
	derives, err = decodeDerives(derivesForm)
	return
}

// encodeParamBounds emits `(parambounds (cap…)…)` — one sub-list per parameter,
// aligned by position; an unbounded parameter is the empty list.
func encodeParamBounds(pb [][]*types.Con, n int) (sexpr, error) {
	items := []sexpr{sa("parambounds")}
	for i := range n {
		var caps []*types.Con
		if i < len(pb) {
			caps = pb[i]
		}
		entry := make([]sexpr, 0, len(caps))
		for _, c := range caps {
			s, err := encodeType(c)
			if err != nil {
				return nil, err
			}
			entry = append(entry, s)
		}
		items = append(items, sl(entry...))
	}
	return sl(items...), nil
}

func decodeParamBounds(l *sexprList, n int, resolve varResolver) ([][]*types.Con, error) {
	entries, err := l.tagged() // drops the "parambounds" tag; errors on a truncated ()
	if err != nil {
		return nil, err
	}
	out := make([][]*types.Con, n)
	for i := 0; i < n && i < len(entries); i++ {
		el, err := asList(entries[i])
		if err != nil {
			return nil, err
		}
		for _, capS := range el.items {
			c, err := decodeCon(capS, resolve)
			if err != nil {
				return nil, err
			}
			out[i] = append(out[i], c)
		}
	}
	return out, nil
}

// encodeDerives emits `(derives cap…)` with capability names in sorted order.
func encodeDerives(d map[string]bool) sexpr {
	items := []sexpr{sa("derives")}
	for _, name := range sortedMapKeys(d) {
		items = append(items, sa(name))
	}
	return sl(items...)
}

func decodeDerives(l *sexprList) (map[string]bool, error) {
	entries, err := l.tagged() // drops the "derives" tag; errors on a truncated ()
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil // (derives) — none
	}
	out := map[string]bool{}
	for _, it := range entries {
		name, err := asAtomText(it)
		if err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Interfaces: (interface Name (params) (embeds C…) (method …)…)
// ---------------------------------------------------------------------------

func encodeInterface(d *ifaceDef) (sexpr, error) {
	embeds := []sexpr{sa("embeds")}
	for _, e := range d.embeds {
		s, err := encodeType(e)
		if err != nil {
			return nil, err
		}
		embeds = append(embeds, s)
	}
	items := []sexpr{sa("interface"), sa(d.name), varList(d.params), sl(embeds...)}
	for _, m := range d.methods {
		me, err := encodeMethod(m)
		if err != nil {
			return nil, err
		}
		items = append(items, me)
	}
	return sl(items...), nil
}

func decodeInterface(l *sexprList) (*ifaceDef, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return nil, err
	}
	paramsForm, err := l.listAt(2)
	if err != nil {
		return nil, err
	}
	pnames, err := names(paramsForm)
	if err != nil {
		return nil, err
	}
	resolve, binders := newVarScope(pnames)
	d := &ifaceDef{name: name, params: binders}
	embForm, err := l.listAt(3)
	if err != nil {
		return nil, err
	}
	embeds, err := embForm.tagged() // drops the "embeds" tag; errors on a truncated ()
	if err != nil {
		return nil, err
	}
	for _, e := range embeds {
		c, err := decodeCon(e, resolve)
		if err != nil {
			return nil, err
		}
		d.embeds = append(d.embeds, c)
	}
	for _, ms := range l.items[4:] {
		ml, err := asList(ms)
		if err != nil {
			return nil, err
		}
		mi, err := decodeMethod(ml, resolve)
		if err != nil {
			return nil, err
		}
		d.methods = append(d.methods, mi)
	}
	return d, nil
}

// ---------------------------------------------------------------------------
// Methods on a type: (impl Owner (method Name recv (param…) result)…)
// ---------------------------------------------------------------------------

func encodeMethods(owner string, ms map[string]*methodInfo) (sexpr, error) {
	items := []sexpr{sa("impl"), sa(owner)}
	for _, name := range sortedMapKeys(ms) {
		me, err := encodeMethod(ms[name])
		if err != nil {
			return nil, err
		}
		items = append(items, me)
	}
	return sl(items...), nil
}

func decodeImpl(l *sexprList, iface *ModuleIface) error {
	owner, err := l.atomAt(1)
	if err != nil {
		return err
	}
	// Method signatures reference the owner type's parameters; resolve them against
	// the owner's already-decoded params so the pointers match (substitution at a
	// call site is by *Var identity).
	resolve := ownerVarScope(iface, owner)
	ms := map[string]*methodInfo{}
	for _, mS := range l.items[2:] {
		ml, err := asList(mS)
		if err != nil {
			return err
		}
		mi, err := decodeMethod(ml, resolve)
		if err != nil {
			return err
		}
		ms[mi.name] = mi
	}
	iface.Methods[owner] = ms
	return nil
}

func encodeMethod(m *methodInfo) (sexpr, error) {
	params := make([]sexpr, len(m.params))
	for i, p := range m.params {
		s, err := encodeType(p)
		if err != nil {
			return nil, err
		}
		params[i] = s
	}
	res, err := encodeType(m.result)
	if err != nil {
		return nil, err
	}
	return sl(sa("method"), sa(m.name), sa(encodeRecv(m.recv)), sl(params...), res), nil
}

func decodeMethod(l *sexprList, resolve varResolver) (*methodInfo, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return nil, err
	}
	recv, err := l.atomAt(2)
	if err != nil {
		return nil, err
	}
	ps, err := l.listAt(3)
	if err != nil {
		return nil, err
	}
	mi := &methodInfo{name: name, recv: decodeRecv(recv)}
	for _, p := range ps.items {
		pt, err := decodeType(p, resolve)
		if err != nil {
			return nil, err
		}
		mi.params = append(mi.params, pt)
	}
	resForm, err := l.at(4)
	if err != nil {
		return nil, err
	}
	if mi.result, err = decodeType(resForm, resolve); err != nil {
		return nil, err
	}
	return mi, nil
}

func encodeRecv(r ast.Receiver) string {
	switch r {
	case ast.RecvRef:
		return "ref"
	case ast.RecvRefMut:
		return "refmut"
	case ast.RecvValue:
		return "self"
	default:
		return "none"
	}
}

func decodeRecv(s string) ast.Receiver {
	switch s {
	case "ref":
		return ast.RecvRef
	case "refmut":
		return ast.RecvRefMut
	case "self":
		return ast.RecvValue
	default:
		return ast.RecvNone
	}
}

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// encodeType serializes a type. A base or nullary constructor is a bare atom, a
// type variable is `(var Name)`, and compound types are tagged forms.
// encodeEach encodes a slice of types into S-expr forms — the recursive list
// shape shared by con-args, fn-params, and tuple-elems — so the per-element
// recurse-and-check is written once rather than at every type-list site.
func encodeEach(ts []types.Type) ([]sexpr, error) {
	out := make([]sexpr, len(ts))
	for i, t := range ts {
		s, err := encodeType(t)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

// decodeEach is the decode dual of encodeEach. It returns nil (not an empty
// slice) for an empty input so a zero-arg type's field stays nil, exactly as the
// hand-written append loops left it.
func decodeEach(items []sexpr, v varResolver) ([]types.Type, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]types.Type, len(items))
	for i, it := range items {
		t, err := decodeType(it, v)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

func encodeType(t types.Type) (sexpr, error) {
	switch t := types.Force(t).(type) {
	case *types.Con:
		if len(t.Args) == 0 {
			return sa(t.Name), nil
		}
		args, err := encodeEach(t.Args)
		if err != nil {
			return nil, err
		}
		return sl(append([]sexpr{sa("con"), sa(t.Name)}, args...)...), nil
	case *types.Fn:
		params, err := encodeEach(t.Params)
		if err != nil {
			return nil, err
		}
		res, err := encodeType(t.Result)
		if err != nil {
			return nil, err
		}
		return sl(sa("fn"), sl(params...), res), nil
	case *types.Tuple:
		elems, err := encodeEach(t.Elems)
		if err != nil {
			return nil, err
		}
		return sl(append([]sexpr{sa("tuple")}, elems...)...), nil
	case *types.Ref:
		mut := "imm"
		if t.Mut {
			mut = "mut"
		}
		elem, err := encodeType(t.Elem)
		if err != nil {
			return nil, err
		}
		return sl(sa("ref"), sa(mut), elem), nil
	case *types.Var:
		return sl(sa("var"), sa(t.Name)), nil
	default:
		return nil, fmt.Errorf(".d.rei: cannot encode type %s", t)
	}
}

func decodeType(s sexpr, v varResolver) (types.Type, error) {
	if a, ok := s.(*sexprAtom); ok {
		if base, ok := types.LookupBase(a.text); ok {
			return base, nil
		}
		return &types.Con{Name: a.text}, nil
	}
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	switch head {
	case "con":
		name, err := l.atomAt(1)
		if err != nil {
			return nil, err
		}
		args, err := decodeEach(l.items[2:], v)
		if err != nil {
			return nil, err
		}
		return &types.Con{Name: name, Args: args}, nil
	case "fn":
		ps, err := l.listAt(1)
		if err != nil {
			return nil, err
		}
		params, err := decodeEach(ps.items, v)
		if err != nil {
			return nil, err
		}
		resForm, err := l.at(2)
		if err != nil {
			return nil, err
		}
		res, err := decodeType(resForm, v)
		if err != nil {
			return nil, err
		}
		return &types.Fn{Params: params, Result: res}, nil
	case "tuple":
		elems, err := decodeEach(l.items[1:], v)
		if err != nil {
			return nil, err
		}
		return &types.Tuple{Elems: elems}, nil
	case "ref":
		mut, err := l.atomAt(1)
		if err != nil {
			return nil, err
		}
		elemForm, err := l.at(2)
		if err != nil {
			return nil, err
		}
		elem, err := decodeType(elemForm, v)
		if err != nil {
			return nil, err
		}
		return &types.Ref{Mut: mut == "mut", Elem: elem}, nil
	case "var":
		name, err := l.atomAt(1)
		if err != nil {
			return nil, err
		}
		return v(name), nil
	default:
		return nil, fmt.Errorf(".d.rei: unknown type form %q", head)
	}
}

// decodeCon decodes a type that must be a constructor (a capability or interface
// constraint).
func decodeCon(s sexpr, v varResolver) (*types.Con, error) {
	t, err := decodeType(s, v)
	if err != nil {
		return nil, err
	}
	c, ok := types.Force(t).(*types.Con)
	if !ok {
		return nil, fmt.Errorf(".d.rei: expected a constraint, got %s", t)
	}
	return c, nil
}

// ---------------------------------------------------------------------------
// Type-variable interning
// ---------------------------------------------------------------------------

// varResolver maps a type-variable name to its interned *types.Var within one
// scope (a scheme, a type declaration, or an interface). Interning is what makes
// a binder list and the body that references it share pointers — instantiation
// and substitution are by *Var identity, so without this every decoded generic
// would carry mismatched variables and fail to type-check.
type varResolver func(name string) *types.Var

// newVarScope builds a resolver over the binder names, returning the binder slice
// (in order) and a resolver that returns one shared *Var per name. A name outside
// the binder set is interned consistently too (same name → same pointer).
func newVarScope(binderNames []string) (varResolver, []*types.Var) {
	byName := make(map[string]*types.Var, len(binderNames))
	binders := make([]*types.Var, len(binderNames))
	for i, n := range binderNames {
		v := &types.Var{Name: n}
		byName[n] = v
		binders[i] = v
	}
	return scopeResolver(byName), binders
}

// ownerVarScope resolves a method's type-variable names against its owner type's
// already-decoded parameters, so method signatures share the owner's *Var
// pointers.
func ownerVarScope(iface *ModuleIface, owner string) varResolver {
	byName := map[string]*types.Var{}
	var params []*types.Var
	if a := iface.ADTs[owner]; a != nil {
		params = a.params
	} else if r := iface.Records[owner]; r != nil {
		params = r.params
	}
	for _, v := range params {
		byName[v.Name] = v
	}
	return scopeResolver(byName)
}

func scopeResolver(byName map[string]*types.Var) varResolver {
	return func(name string) *types.Var {
		if v, ok := byName[name]; ok {
			return v
		}
		v := &types.Var{Name: name}
		byName[name] = v
		return v
	}
}

// varList renders a parameter list as a list of bare name atoms.
func varList(vars []*types.Var) *sexprList {
	items := make([]sexpr, len(vars))
	for i, v := range vars {
		items[i] = sa(v.Name)
	}
	return sl(items...)
}

// ---------------------------------------------------------------------------
// S-expression data model — a tiny pure core: builders, renderer, total reader,
// and guarded destructuring. No panics; malformed input is an error.
// ---------------------------------------------------------------------------

type sexpr interface{ isSexpr() }

type sexprAtom struct{ text string }
type sexprList struct{ items []sexpr }

func (*sexprAtom) isSexpr() {}
func (*sexprList) isSexpr() {}

// sa builds a bare atom; sq builds a quoted-string atom; sl builds a list.
func sa(text string) *sexprAtom    { return &sexprAtom{text: text} }
func sq(text string) *sexprAtom    { return &sexprAtom{text: strconv.Quote(text)} }
func sl(items ...sexpr) *sexprList { return &sexprList{items: items} }

func render(s sexpr) string {
	switch s := s.(type) {
	case *sexprAtom:
		return s.text
	case *sexprList:
		parts := make([]string, len(s.items))
		for i, it := range s.items {
			parts[i] = render(it)
		}
		return "(" + strings.Join(parts, " ") + ")"
	default:
		return ""
	}
}

// parseForms reads every top-level form from text. It is whitespace-tolerant
// (spaces, tabs, newlines, carriage returns) and skips `;`-to-end-of-line
// comments, so a `.d.rei` may be reformatted or annotated without breaking.
func parseForms(text string) ([]sexpr, error) {
	r := &reader{s: text}
	var forms []sexpr
	for {
		r.skip()
		if r.eof() {
			return forms, nil
		}
		f, err := r.form()
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
}

type reader struct {
	s string
	i int
}

func (r *reader) eof() bool { return r.i >= len(r.s) }

func (r *reader) skip() {
	for !r.eof() {
		switch c := r.s[r.i]; c {
		case ' ', '\t', '\n', '\r':
			r.i++
		case ';':
			for !r.eof() && r.s[r.i] != '\n' {
				r.i++
			}
		default:
			return
		}
	}
}

func (r *reader) form() (sexpr, error) {
	if r.eof() {
		return nil, fmt.Errorf(".d.rei: unexpected end of input")
	}
	switch c := r.s[r.i]; c {
	case '(':
		r.i++
		l := &sexprList{}
		for {
			r.skip()
			if r.eof() {
				return nil, fmt.Errorf(".d.rei: unterminated list")
			}
			if r.s[r.i] == ')' {
				r.i++
				return l, nil
			}
			it, err := r.form()
			if err != nil {
				return nil, err
			}
			l.items = append(l.items, it)
		}
	case ')':
		return nil, fmt.Errorf(".d.rei: unexpected ')'")
	case '"':
		return r.str()
	default:
		return r.atom(), nil
	}
}

func (r *reader) str() (sexpr, error) {
	j := r.i + 1
	for j < len(r.s) {
		if r.s[j] == '\\' { // an escaped character is part of the string
			j += 2
			continue
		}
		if r.s[j] == '"' {
			break
		}
		j++
	}
	if j >= len(r.s) {
		return nil, fmt.Errorf(".d.rei: unterminated string")
	}
	tok := r.s[r.i : j+1]
	r.i = j + 1
	return &sexprAtom{text: tok}, nil
}

func (r *reader) atom() *sexprAtom {
	j := r.i
	for j < len(r.s) {
		switch r.s[j] {
		case ' ', '\t', '\n', '\r', '(', ')':
			tok := r.s[r.i:j]
			r.i = j
			return &sexprAtom{text: tok}
		}
		j++
	}
	tok := r.s[r.i:]
	r.i = j
	return &sexprAtom{text: tok}
}

// --- guarded destructuring ---

func asList(s sexpr) (*sexprList, error) {
	if l, ok := s.(*sexprList); ok {
		return l, nil
	}
	return nil, fmt.Errorf(".d.rei: expected a list, got %q", render(s))
}

func asAtomText(s sexpr) (string, error) {
	if a, ok := s.(*sexprAtom); ok {
		return a.text, nil
	}
	return "", fmt.Errorf(".d.rei: expected an atom, got %q", render(s))
}

func (l *sexprList) at(i int) (sexpr, error) {
	if i < 0 || i >= len(l.items) {
		return nil, fmt.Errorf(".d.rei: form %q is missing element %d", render(l), i)
	}
	return l.items[i], nil
}

func (l *sexprList) head() (string, error) {
	if len(l.items) == 0 {
		return "", fmt.Errorf(".d.rei: empty form")
	}
	return asAtomText(l.items[0])
}

// tagged returns the elements after a `(tag …)` form's leading tag atom, erroring
// on an empty list (where the tag itself is missing). Every decoder that skips a
// head tag goes through this, so a truncated form is a descriptive error rather
// than a slice-bounds panic — keeping the loader total over malformed input.
func (l *sexprList) tagged() ([]sexpr, error) {
	if len(l.items) == 0 {
		return nil, fmt.Errorf(".d.rei: expected a tagged form, got %q", render(l))
	}
	return l.items[1:], nil
}

func (l *sexprList) atomAt(i int) (string, error) {
	it, err := l.at(i)
	if err != nil {
		return "", err
	}
	return asAtomText(it)
}

func (l *sexprList) listAt(i int) (*sexprList, error) {
	it, err := l.at(i)
	if err != nil {
		return nil, err
	}
	return asList(it)
}

// names extracts the atom names of a list (e.g. a parameter list).
func names(l *sexprList) ([]string, error) {
	out := make([]string, len(l.items))
	for i, it := range l.items {
		n, err := asAtomText(it)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

func unquote(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s
}

// sortedMapKeys returns a map's keys in sorted order — the single helper every
// deterministic emission uses, so iteration order is never a source of churn.
func sortedMapKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
