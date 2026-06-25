package sema

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"rei/internal/types"
)

// .d.rei is the serialized public interface of a compiled rei module — the
// rei-type interchange format (M-C). It lets a downstream project type-check
// against a dependency without recompiling its source: a rei library ships a
// `.d.rei` (emitted by the build) next to its compiled Go, and a consumer loads
// it to recover the rei-level types the compiled Go can't express. The format is
// a small S-expression; types are encoded by encodeType below.

// EmitDRei serializes a module interface to `.d.rei` text.
func EmitDRei(iface *ModuleIface) string {
	var b strings.Builder
	fmt.Fprintf(&b, "(module %q %q)\n", iface.GoImportPath, iface.GoPkgName)
	for _, name := range sortedKeys(iface.adtNames()) {
		a := iface.ADTs[name]
		fmt.Fprintf(&b, "(adt %s (%s)", name, joinVarNames(a.params))
		for _, v := range a.variants {
			fmt.Fprintf(&b, " (variant %s", v.name)
			if v.isRecord {
				// Record-form payload: `(record (field type) …)`, preserving labels.
				b.WriteString(" (record")
				for i, f := range v.fields {
					fmt.Fprintf(&b, " (%s %s)", v.fieldNames[i], encodeType(f))
				}
				b.WriteString(")")
			} else {
				for _, f := range v.fields {
					b.WriteString(" " + encodeType(f))
				}
			}
			b.WriteString(")")
		}
		b.WriteString(")\n")
	}
	for _, name := range sortedKeys(iface.recordNames()) {
		r := iface.Records[name]
		fmt.Fprintf(&b, "(record %s (%s)", name, joinVarNames(r.params))
		for _, f := range r.fields {
			fmt.Fprintf(&b, " (field %s %s)", f.name, encodeType(f.typ))
		}
		b.WriteString(")\n")
	}
	for _, name := range sortedKeys(iface.funcNames()) {
		sch := iface.Funcs[name]
		fmt.Fprintf(&b, "(fn %s (%s) %s)\n", name, joinVarNames(sch.Vars), encodeType(sch.Type))
	}
	return b.String()
}

// LoadDRei parses `.d.rei` text into a module interface.
func LoadDRei(text string) (*ModuleIface, error) {
	iface := &ModuleIface{
		Funcs:   map[string]*types.Scheme{},
		ADTs:    map[string]*adtDef{},
		Records: map[string]*recordDef{},
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		nodes, err := parseSexpr(line)
		if err != nil {
			return nil, err
		}
		l, ok := nodes.(*sexprList)
		if !ok || len(l.items) == 0 {
			return nil, fmt.Errorf(".d.rei: expected a form, got %q", line)
		}
		head, _ := l.items[0].(*sexprAtom)
		switch head.text {
		case "module":
			iface.GoImportPath = unquote(l.items[1])
			iface.GoPkgName = unquote(l.items[2])
		case "adt":
			a := &adtDef{name: atom(l.items[1]), params: decodeVars(l.items[2])}
			for _, it := range l.items[3:] {
				vl := it.(*sexprList) // (variant Name <payload>)
				vd := &variantDef{name: atom(vl.items[1])}
				rest := vl.items[2:]
				if rec, ok := recordPayload(rest); ok {
					// Record-form payload `(record (field type) …)`.
					vd.isRecord = true
					for _, it := range rec {
						fl := it.(*sexprList) // (fieldname type)
						vd.fieldNames = append(vd.fieldNames, atom(fl.items[0]))
						vd.fields = append(vd.fields, decodeType(fl.items[1]))
					}
				} else {
					for _, ft := range rest {
						vd.fields = append(vd.fields, decodeType(ft))
					}
				}
				a.variants = append(a.variants, vd)
			}
			iface.ADTs[a.name] = a
		case "record":
			r := &recordDef{name: atom(l.items[1]), params: decodeVars(l.items[2])}
			for _, it := range l.items[3:] {
				fl := it.(*sexprList) // (field name type)
				r.fields = append(r.fields, fieldDef{name: atom(fl.items[1]), typ: decodeType(fl.items[2])})
			}
			iface.Records[r.name] = r
		case "fn":
			vars := decodeVars(l.items[2])
			iface.Funcs[atom(l.items[1])] = &types.Scheme{Vars: vars, Type: decodeType(l.items[3])}
		default:
			return nil, fmt.Errorf(".d.rei: unknown form %q", head.text)
		}
	}
	return iface, nil
}

// ---------------------------------------------------------------------------
// type encoding
// ---------------------------------------------------------------------------

// recordPayload reports whether a `(variant Name …)` payload is the record form
// `(record (field type) …)`, returning the field forms when so.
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

func encodeType(t types.Type) string {
	switch t := types.Force(t).(type) {
	case *types.Con:
		if len(t.Args) == 0 {
			return t.Name
		}
		parts := make([]string, len(t.Args))
		for i, a := range t.Args {
			parts[i] = encodeType(a)
		}
		return "(con " + t.Name + " " + strings.Join(parts, " ") + ")"
	case *types.Fn:
		ps := make([]string, len(t.Params))
		for i, p := range t.Params {
			ps[i] = encodeType(p)
		}
		return "(fn (" + strings.Join(ps, " ") + ") " + encodeType(t.Result) + ")"
	case *types.Tuple:
		es := make([]string, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = encodeType(e)
		}
		return "(tuple " + strings.Join(es, " ") + ")"
	case *types.Ref:
		mut := "imm"
		if t.Mut {
			mut = "mut"
		}
		return "(ref " + mut + " " + encodeType(t.Elem) + ")"
	case *types.Var:
		return "(var " + t.Name + ")"
	default:
		return "any"
	}
}

func decodeType(n sexpr) types.Type {
	if a, ok := n.(*sexprAtom); ok {
		if base, ok := types.LookupBase(a.text); ok {
			return base
		}
		return &types.Con{Name: a.text}
	}
	l := n.(*sexprList)
	switch atom(l.items[0]) {
	case "con":
		c := &types.Con{Name: atom(l.items[1])}
		for _, a := range l.items[2:] {
			c.Args = append(c.Args, decodeType(a))
		}
		return c
	case "fn":
		fn := &types.Fn{}
		for _, p := range l.items[1].(*sexprList).items {
			fn.Params = append(fn.Params, decodeType(p))
		}
		fn.Result = decodeType(l.items[2])
		return fn
	case "tuple":
		t := &types.Tuple{}
		for _, e := range l.items[1:] {
			t.Elems = append(t.Elems, decodeType(e))
		}
		return t
	case "ref":
		return &types.Ref{Mut: atom(l.items[1]) == "mut", Elem: decodeType(l.items[2])}
	case "var":
		return &types.Var{Name: atom(l.items[1])}
	}
	return &types.Con{Name: "any"}
}

func decodeVars(n sexpr) []*types.Var {
	l, ok := n.(*sexprList)
	if !ok {
		return nil
	}
	vars := make([]*types.Var, 0, len(l.items))
	for _, it := range l.items {
		vars = append(vars, &types.Var{Name: atom(it)})
	}
	return vars
}

// ---------------------------------------------------------------------------
// tiny S-expression reader
// ---------------------------------------------------------------------------

type sexpr interface{ isSexpr() }

type sexprAtom struct{ text string }
type sexprList struct{ items []sexpr }

func (*sexprAtom) isSexpr() {}
func (*sexprList) isSexpr() {}

func parseSexpr(s string) (sexpr, error) {
	p := &sexprParser{s: s}
	p.skipSpace()
	node, err := p.parse()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return nil, fmt.Errorf(".d.rei: trailing input %q", p.s[p.i:])
	}
	return node, nil
}

type sexprParser struct {
	s string
	i int
}

func (p *sexprParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *sexprParser) parse() (sexpr, error) {
	if p.i >= len(p.s) {
		return nil, fmt.Errorf(".d.rei: unexpected end of input")
	}
	if p.s[p.i] == '(' {
		p.i++ // consume '('
		l := &sexprList{}
		for {
			p.skipSpace()
			if p.i >= len(p.s) {
				return nil, fmt.Errorf(".d.rei: unterminated list")
			}
			if p.s[p.i] == ')' {
				p.i++
				return l, nil
			}
			item, err := p.parse()
			if err != nil {
				return nil, err
			}
			l.items = append(l.items, item)
		}
	}
	if p.s[p.i] == '"' {
		j := p.i + 1
		for j < len(p.s) && p.s[j] != '"' {
			j++
		}
		tok := p.s[p.i : j+1]
		p.i = j + 1
		return &sexprAtom{text: tok}, nil
	}
	j := p.i
	for j < len(p.s) && p.s[j] != ' ' && p.s[j] != '\t' && p.s[j] != '(' && p.s[j] != ')' {
		j++
	}
	tok := p.s[p.i:j]
	p.i = j
	return &sexprAtom{text: tok}, nil
}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

func atom(n sexpr) string {
	if a, ok := n.(*sexprAtom); ok {
		return a.text
	}
	return ""
}

func unquote(n sexpr) string {
	s := atom(n)
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s
}

func joinVarNames(vars []*types.Var) string {
	names := make([]string, len(vars))
	for i, v := range vars {
		names[i] = v.Name
	}
	return strings.Join(names, " ")
}

func (m *ModuleIface) adtNames() map[string]bool    { return keySet(m.ADTs) }
func (m *ModuleIface) recordNames() map[string]bool { return keySetR(m.Records) }
func (m *ModuleIface) funcNames() map[string]bool   { return keySetF(m.Funcs) }

func keySet(m map[string]*adtDef) map[string]bool {
	s := map[string]bool{}
	for k := range m {
		s[k] = true
	}
	return s
}
func keySetR(m map[string]*recordDef) map[string]bool {
	s := map[string]bool{}
	for k := range m {
		s[k] = true
	}
	return s
}
func keySetF(m map[string]*types.Scheme) map[string]bool {
	s := map[string]bool{}
	for k := range m {
		s[k] = true
	}
	return s
}

func sortedKeys(m map[string]bool) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
