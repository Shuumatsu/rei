package iface

import (
	"fmt"
	"strings"

	"rei.dev/ir/core/types"
)

// .d.rei is the serialized public interface of a compiled rei module. It lets a
// downstream project type-check against a dependency without recompiling its source:
// a rei library ships a `.d.rei` next to its compiled Go, and a consumer loads it to
// recover the rei-level types the compiled Go cannot express.
//
// The codec is a total isomorphism over *Module: Emit serializes the whole interface
// and Load reconstructs an equal one, with `decode ∘ encode = identity`
// (TestDReiRoundTrip). Encoding cannot fail — ir/core/types is sealed and holds no
// unrepresentable form — so Emit returns no error.
//
// Every encode/decode pair below is a pure function over the S-expression data model
// (sexpr.go), so the codec is testable in isolation.

// ---------------------------------------------------------------------------
// Top level
// ---------------------------------------------------------------------------

// Emit serializes a module interface to `.d.rei` text.
func Emit(m *Module) string {
	var b strings.Builder
	for _, f := range encodeModule(m) {
		b.WriteString(render(f))
		b.WriteByte('\n')
	}
	return b.String()
}

// Load parses `.d.rei` text into a module interface. Malformed input yields a
// descriptive error rather than a panic.
func Load(text string) (*Module, error) {
	forms, err := parseForms(text)
	if err != nil {
		return nil, err
	}
	m := New()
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
			m.GoImportPath, m.GoPkgName = unquote(ip), unquote(pk)
		case "dep":
			path, err := l.atomAt(1)
			if err != nil {
				return nil, err
			}
			m.Deps = append(m.Deps, unquote(path))
		case "adt":
			a, err := decodeADT(l)
			if err != nil {
				return nil, err
			}
			m.ADTs[a.Name] = a
		case "record":
			r, err := decodeRecord(l)
			if err != nil {
				return nil, err
			}
			m.Records[r.Name] = r
		case "interface":
			d, err := decodeInterface(l)
			if err != nil {
				return nil, err
			}
			m.Interfaces[d.Name] = d
		case "alias":
			name, a, err := decodeAlias(l)
			if err != nil {
				return nil, err
			}
			m.Aliases[name] = a
		case "fn":
			name, sch, err := decodeScheme(l)
			if err != nil {
				return nil, err
			}
			m.Funcs[name] = sch
		case "impl":
			owner, ms, err := decodeImpl(l)
			if err != nil {
				return nil, err
			}
			m.Methods[owner] = ms
		default:
			return nil, fmt.Errorf(".d.rei: unknown form %q", head)
		}
	}
	return m, nil
}

// encodeModule renders an interface as an ordered list of top-level forms: the module
// header, then types, interfaces, functions, and impls — each group sorted, so the
// output is stable.
func encodeModule(m *Module) []sexpr {
	forms := []sexpr{sl(sa("module"), sq(m.GoImportPath), sq(m.GoPkgName))}
	for _, dep := range m.Deps {
		forms = append(forms, sl(sa("dep"), sq(dep)))
	}
	for _, name := range sortedMapKeys(m.ADTs) {
		forms = append(forms, encodeADT(m.ADTs[name]))
	}
	for _, name := range sortedMapKeys(m.Records) {
		forms = append(forms, encodeRecord(m.Records[name]))
	}
	for _, name := range sortedMapKeys(m.Interfaces) {
		forms = append(forms, encodeInterface(m.Interfaces[name]))
	}
	for _, name := range sortedMapKeys(m.Aliases) {
		a := m.Aliases[name]
		forms = append(forms, sl(sa("alias"), sa(name), paramList(a.Params), encodeType(a.Target)))
	}
	for _, name := range sortedMapKeys(m.Funcs) {
		forms = append(forms, encodeScheme(name, m.Funcs[name]))
	}
	for _, owner := range sortedMapKeys(m.Methods) {
		forms = append(forms, encodeMethods(owner, m.Methods[owner]))
	}
	return forms
}

// ---------------------------------------------------------------------------
// Schemes (functions): (fn Name (v…) Type (bounds (v cap…)…)?)
// ---------------------------------------------------------------------------

func encodeScheme(name string, sch *Scheme) sexpr {
	items := []sexpr{sa("fn"), sa(name), paramList(sch.Params), encodeType(sch.Type)}
	if bounds := encodeBounds(sch.Params); bounds != nil {
		items = append(items, bounds)
	}
	return sl(items...)
}

func decodeScheme(l *sexprList) (string, *Scheme, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return "", nil, err
	}
	params, err := decodeParamList(l, 2)
	if err != nil {
		return "", nil, err
	}
	bodyForm, err := l.at(3)
	if err != nil {
		return "", nil, err
	}
	body, err := decodeType(bodyForm)
	if err != nil {
		return "", nil, err
	}
	if len(l.items) > 4 {
		if err := decodeBounds(l.items[4], params); err != nil {
			return "", nil, err
		}
	}
	return name, &Scheme{Params: params, Type: body}, nil
}

// encodeBounds emits `(bounds (vName cap…)…)` for the parameters that carry
// constraints, in binder order, or nil when there are none.
func encodeBounds(params []Param) sexpr {
	items := []sexpr{sa("bounds")}
	for _, p := range params {
		if len(p.Bounds) == 0 {
			continue
		}
		entry := []sexpr{sa(p.Name)}
		for _, c := range p.Bounds {
			entry = append(entry, encodeType(c))
		}
		items = append(items, sl(entry...))
	}
	if len(items) == 1 {
		return nil
	}
	return sl(items...)
}

// decodeBounds fills in the bounds of the already-decoded parameters, matching by
// name. A bound on an unknown name is ignored: the binder list is authoritative.
func decodeBounds(s sexpr, params []Param) error {
	l, err := asList(s)
	if err != nil {
		return err
	}
	entries, err := l.tagged() // drops the "bounds" tag; errors on a truncated ()
	if err != nil {
		return err
	}
	for _, e := range entries {
		el, err := asList(e)
		if err != nil {
			return err
		}
		vname, err := el.atomAt(0)
		if err != nil {
			return err
		}
		caps, err := decodeCons(el.items[1:])
		if err != nil {
			return err
		}
		for i := range params {
			if params[i].Name == vname {
				params[i].Bounds = caps
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Sum types: (adt Name (params) (parambounds …) (derives …) (variant …)…)
// ---------------------------------------------------------------------------

func encodeADT(a *ADT) sexpr {
	items := []sexpr{sa("adt"), sa(a.Name), paramList(a.Params), encodeParamBounds(a.Params), encodeDerives(a.Derives)}
	for _, v := range a.Variants {
		items = append(items, encodeVariant(v))
	}
	return sl(items...)
}

func decodeADT(l *sexprList) (*ADT, error) {
	name, params, derives, err := decodeTypeHeader(l)
	if err != nil {
		return nil, err
	}
	a := &ADT{Name: name, Params: params, Derives: derives}
	for _, vs := range l.items[5:] {
		v, err := decodeVariant(vs)
		if err != nil {
			return nil, err
		}
		a.Variants = append(a.Variants, v)
	}
	return a, nil
}

func encodeVariant(v Variant) sexpr {
	items := []sexpr{sa("variant"), sa(v.Name)}
	if v.IsRecord {
		rec := []sexpr{sa("record")}
		for i, f := range v.Fields {
			rec = append(rec, sl(sa(v.FieldNames[i]), encodeType(f)))
		}
		return sl(append(items, sl(rec...))...)
	}
	for _, f := range v.Fields {
		items = append(items, encodeType(f))
	}
	return sl(items...)
}

func decodeVariant(s sexpr) (Variant, error) {
	l, err := asList(s)
	if err != nil {
		return Variant{}, err
	}
	name, err := l.atomAt(1)
	if err != nil {
		return Variant{}, err
	}
	v := Variant{Name: name}
	rest := l.items[2:]
	if rec, ok := recordPayload(rest); ok {
		v.IsRecord = true
		for _, it := range rec {
			fl, err := asList(it) // (fieldname type)
			if err != nil {
				return Variant{}, err
			}
			fname, err := fl.atomAt(0)
			if err != nil {
				return Variant{}, err
			}
			ft, err := decodeTypeAt(fl, 1)
			if err != nil {
				return Variant{}, err
			}
			v.FieldNames = append(v.FieldNames, fname)
			v.Fields = append(v.Fields, ft)
		}
		return v, nil
	}
	for _, ftForm := range rest {
		ft, err := decodeType(ftForm)
		if err != nil {
			return Variant{}, err
		}
		v.Fields = append(v.Fields, ft)
		v.FieldNames = append(v.FieldNames, "")
	}
	return v, nil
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

func encodeRecord(r *Record) sexpr {
	items := []sexpr{sa("record"), sa(r.Name), paramList(r.Params), encodeParamBounds(r.Params), encodeDerives(r.Derives)}
	for _, f := range r.Fields {
		items = append(items, sl(sa("field"), sa(f.Name), encodeType(f.Type)))
	}
	return sl(items...)
}

func decodeRecord(l *sexprList) (*Record, error) {
	name, params, derives, err := decodeTypeHeader(l)
	if err != nil {
		return nil, err
	}
	r := &Record{Name: name, Params: params, Derives: derives}
	for _, fs := range l.items[5:] {
		fl, err := asList(fs) // (field name type)
		if err != nil {
			return nil, err
		}
		fname, err := fl.atomAt(1)
		if err != nil {
			return nil, err
		}
		ft, err := decodeTypeAt(fl, 2)
		if err != nil {
			return nil, err
		}
		r.Fields = append(r.Fields, Field{Name: fname, Type: ft})
	}
	return r, nil
}

// decodeTypeHeader decodes the shared prefix of an `adt`/`record` form: name,
// parameters with their bounds, and derived capabilities.
func decodeTypeHeader(l *sexprList) (string, []Param, map[string]bool, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return "", nil, nil, err
	}
	params, err := decodeParamList(l, 2)
	if err != nil {
		return "", nil, nil, err
	}
	pbForm, err := l.listAt(3)
	if err != nil {
		return "", nil, nil, err
	}
	if err := decodeParamBounds(pbForm, params); err != nil {
		return "", nil, nil, err
	}
	derivesForm, err := l.listAt(4)
	if err != nil {
		return "", nil, nil, err
	}
	derives, err := decodeDerives(derivesForm)
	if err != nil {
		return "", nil, nil, err
	}
	return name, params, derives, nil
}

// encodeParamBounds emits `(parambounds (cap…)…)` — one sub-list per parameter,
// aligned by position; an unbounded parameter is the empty list. It is redundant with
// the `bounds` form a scheme uses, and kept because the two forms are read by
// different decoders.
func encodeParamBounds(params []Param) sexpr {
	items := []sexpr{sa("parambounds")}
	for _, p := range params {
		entry := make([]sexpr, 0, len(p.Bounds))
		for _, c := range p.Bounds {
			entry = append(entry, encodeType(c))
		}
		items = append(items, sl(entry...))
	}
	return sl(items...)
}

func decodeParamBounds(l *sexprList, params []Param) error {
	entries, err := l.tagged() // drops the "parambounds" tag; errors on a truncated ()
	if err != nil {
		return err
	}
	for i := 0; i < len(params) && i < len(entries); i++ {
		el, err := asList(entries[i])
		if err != nil {
			return err
		}
		caps, err := decodeCons(el.items)
		if err != nil {
			return err
		}
		params[i].Bounds = caps
	}
	return nil
}

// encodeDerives emits `(derives cap…)` with capability names in sorted order.
func encodeDerives(d map[string]bool) sexpr {
	items := []sexpr{sa("derives")}
	for _, name := range sortedMapKeys(d) {
		if d[name] {
			items = append(items, sa(name))
		}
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

func encodeInterface(d *Interface) sexpr {
	embeds := []sexpr{sa("embeds")}
	for _, e := range d.Embeds {
		embeds = append(embeds, encodeType(e))
	}
	items := []sexpr{sa("interface"), sa(d.Name), paramList(d.Params), sl(embeds...)}
	for _, m := range d.Methods {
		items = append(items, encodeMethod(m))
	}
	return sl(items...)
}

func decodeInterface(l *sexprList) (*Interface, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return nil, err
	}
	params, err := decodeParamList(l, 2)
	if err != nil {
		return nil, err
	}
	d := &Interface{Name: name, Params: params}
	embForm, err := l.listAt(3)
	if err != nil {
		return nil, err
	}
	embeds, err := embForm.tagged() // drops the "embeds" tag; errors on a truncated ()
	if err != nil {
		return nil, err
	}
	if d.Embeds, err = decodeCons(embeds); err != nil {
		return nil, err
	}
	for _, ms := range l.items[4:] {
		ml, err := asList(ms)
		if err != nil {
			return nil, err
		}
		mi, err := decodeMethod(ml)
		if err != nil {
			return nil, err
		}
		d.Methods = append(d.Methods, mi)
	}
	return d, nil
}

// ---------------------------------------------------------------------------
// Methods on a type: (impl Owner (method Name recv (param…) result)…)
// ---------------------------------------------------------------------------

func encodeMethods(owner string, ms map[string]*Method) sexpr {
	items := []sexpr{sa("impl"), sa(owner)}
	for _, name := range sortedMapKeys(ms) {
		items = append(items, encodeMethod(ms[name]))
	}
	return sl(items...)
}

func decodeImpl(l *sexprList) (string, map[string]*Method, error) {
	owner, err := l.atomAt(1)
	if err != nil {
		return "", nil, err
	}
	ms := map[string]*Method{}
	for _, mS := range l.items[2:] {
		ml, err := asList(mS)
		if err != nil {
			return "", nil, err
		}
		mi, err := decodeMethod(ml)
		if err != nil {
			return "", nil, err
		}
		ms[mi.Name] = mi
	}
	return owner, ms, nil
}

func encodeMethod(m *Method) sexpr {
	params := make([]sexpr, len(m.Params))
	for i, p := range m.Params {
		params[i] = encodeType(p)
	}
	return sl(sa("method"), sa(m.Name), sa(encodeRecv(m.Recv)), sl(params...), encodeType(m.Result))
}

func decodeMethod(l *sexprList) (*Method, error) {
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
	m := &Method{Name: name, Recv: decodeRecv(recv)}
	if m.Params, err = decodeEach(ps.items); err != nil {
		return nil, err
	}
	if m.Result, err = decodeTypeAt(l, 4); err != nil {
		return nil, err
	}
	return m, nil
}

func encodeRecv(r Receiver) string {
	switch r {
	case RecvRef:
		return "ref"
	case RecvRefMut:
		return "refmut"
	case RecvValue:
		return "self"
	default:
		return "none"
	}
}

func decodeRecv(s string) Receiver {
	switch s {
	case "ref":
		return RecvRef
	case "refmut":
		return RecvRefMut
	case "self":
		return RecvValue
	default:
		return RecvNone
	}
}

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// encodeType serializes a type: a base or nullary constructor is a bare atom, a type
// variable is `(var Name)`, and compound types are tagged forms. It is total — every
// form of ir/core/types has an encoding — which is what makes Emit infallible.
func encodeType(t types.Type) sexpr {
	switch t := t.(type) {
	case *types.Con:
		if len(t.Args) == 0 {
			return sa(t.Name)
		}
		return sl(append([]sexpr{sa("con"), sa(t.Name)}, encodeEach(t.Args)...)...)
	case *types.Fn:
		return sl(sa("fn"), sl(encodeEach(t.Params)...), encodeType(t.Result))
	case *types.Tuple:
		return sl(append([]sexpr{sa("tuple")}, encodeEach(t.Elems)...)...)
	case *types.Ref:
		mut := "imm"
		if t.Mut {
			mut = "mut"
		}
		return sl(sa("ref"), sa(mut), encodeType(t.Elem))
	case *types.Var:
		return sl(sa("var"), sa(t.Name))
	default:
		return sa("Unit") // an absent type; ir/core/types has no other inhabitant
	}
}

// encodeEach encodes a slice of types — the shape shared by con-args, fn-params and
// tuple-elems.
func encodeEach(ts []types.Type) []sexpr {
	out := make([]sexpr, len(ts))
	for i, t := range ts {
		out[i] = encodeType(t)
	}
	return out
}

func decodeType(s sexpr) (types.Type, error) {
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
		args, err := decodeEach(l.items[2:])
		if err != nil {
			return nil, err
		}
		return &types.Con{Name: name, Args: args}, nil
	case "fn":
		ps, err := l.listAt(1)
		if err != nil {
			return nil, err
		}
		params, err := decodeEach(ps.items)
		if err != nil {
			return nil, err
		}
		res, err := decodeTypeAt(l, 2)
		if err != nil {
			return nil, err
		}
		return &types.Fn{Params: params, Result: res}, nil
	case "tuple":
		elems, err := decodeEach(l.items[1:])
		if err != nil {
			return nil, err
		}
		return &types.Tuple{Elems: elems}, nil
	case "ref":
		mut, err := l.atomAt(1)
		if err != nil {
			return nil, err
		}
		elem, err := decodeTypeAt(l, 2)
		if err != nil {
			return nil, err
		}
		return &types.Ref{Mut: mut == "mut", Elem: elem}, nil
	case "var":
		name, err := l.atomAt(1)
		if err != nil {
			return nil, err
		}
		// A variable is its name (CORE_IR.md §2.2.4), so decoding needs no interning
		// scope to make a binder and its uses share identity.
		return &types.Var{Name: name}, nil
	default:
		return nil, fmt.Errorf(".d.rei: unknown type form %q", head)
	}
}

// decodeTypeAt decodes the type at index i of a form.
func decodeTypeAt(l *sexprList, i int) (types.Type, error) {
	form, err := l.at(i)
	if err != nil {
		return nil, err
	}
	return decodeType(form)
}

// decodeEach returns nil (not an empty slice) for empty input, so a zero-arg type's
// field stays nil and round-trips.
func decodeEach(items []sexpr) ([]types.Type, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]types.Type, len(items))
	for i, it := range items {
		t, err := decodeType(it)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

// decodeCons decodes types that must be constructors (capability or interface
// constraints).
func decodeCons(items []sexpr) ([]*types.Con, error) {
	var out []*types.Con
	for _, s := range items {
		t, err := decodeType(s)
		if err != nil {
			return nil, err
		}
		c, ok := t.(*types.Con)
		if !ok {
			return nil, fmt.Errorf(".d.rei: expected a constraint, got %s", t)
		}
		out = append(out, c)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Parameters and aliases
// ---------------------------------------------------------------------------

// paramList renders a parameter list as bare name atoms; bounds travel in their own
// form, so this stays the plain binder list the format has always used.
func paramList(ps []Param) *sexprList {
	items := make([]sexpr, len(ps))
	for i, p := range ps {
		items[i] = sa(p.Name)
	}
	return sl(items...)
}

func decodeParamList(l *sexprList, i int) ([]Param, error) {
	form, err := l.listAt(i)
	if err != nil {
		return nil, err
	}
	pnames, err := names(form)
	if err != nil {
		return nil, err
	}
	if len(pnames) == 0 {
		return nil, nil
	}
	ps := make([]Param, len(pnames))
	for j, n := range pnames {
		ps[j] = Param{Name: n}
	}
	return ps, nil
}

func decodeAlias(l *sexprList) (string, *Alias, error) {
	name, err := l.atomAt(1)
	if err != nil {
		return "", nil, err
	}
	params, err := decodeParamList(l, 2)
	if err != nil {
		return "", nil, err
	}
	target, err := decodeTypeAt(l, 3)
	if err != nil {
		return "", nil, err
	}
	return name, &Alias{Params: params, Target: target}, nil
}
