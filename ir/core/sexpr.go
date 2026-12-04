package core

import (
	"fmt"
	"strconv"
	"strings"

	"rei.dev/types"
)

type sexpr interface{ isSexpr() }

type sexprAtom struct{ text string }
type sexprList struct{ items []sexpr }

func (*sexprAtom) isSexpr() {}
func (*sexprList) isSexpr() {}

func sa(text string) *sexprAtom { return &sexprAtom{text: text} }
func sq(text string) *sexprAtom { return &sexprAtom{text: strconv.Quote(text)} }
func si(n int) *sexprAtom       { return &sexprAtom{text: strconv.Itoa(n)} }
func sb(b bool) *sexprAtom {
	if b {
		return sa("#t")
	}
	return sa("#f")
}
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

func Emit(m *Module) string {
	var b strings.Builder
	for _, f := range encodeModule(m) {
		b.WriteString(render(f))
		b.WriteByte('\n')
	}
	return b.String()
}

func Load(text string) (*Module, error) {
	forms, err := parseForms(text)
	if err != nil {
		return nil, err
	}
	m := &Module{}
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
		case "core-module":
			path, err := l.strAt(1)
			if err != nil {
				return nil, err
			}
			m.Path = path
		case "import":
			path, err := l.strAt(1)
			if err != nil {
				return nil, err
			}
			alias, err := l.strAt(2)
			if err != nil {
				return nil, err
			}
			m.Imports = append(m.Imports, Import{Path: path, Alias: alias})
		case "foreign-type":
			ft, err := decodeForeignType(l)
			if err != nil {
				return nil, err
			}
			m.Foreign = append(m.Foreign, ft)
		default:
			d, err := decodeDecl(l)
			if err != nil {
				return nil, err
			}
			m.Decls = append(m.Decls, d)
		}
	}
	return m, nil
}

func encodeModule(m *Module) []sexpr {
	forms := []sexpr{sl(sa("core-module"), sq(m.Path))}
	for _, imp := range m.Imports {
		forms = append(forms, sl(sa("import"), sq(imp.Path), sq(imp.Alias)))
	}
	for _, ft := range m.Foreign {
		forms = append(forms, encodeForeignType(ft))
	}
	for _, d := range m.Decls {
		forms = append(forms, encodeDecl(d))
	}
	return forms
}

func encodeForeignType(ft ForeignType) sexpr {
	derives := make([]sexpr, len(ft.Derives))
	for i, d := range ft.Derives {
		derives[i] = sa(d)
	}
	vars := make([]sexpr, len(ft.Variants))
	for i, v := range ft.Variants {
		vars[i] = encodeVariant(v)
	}
	return sl(sa("foreign-type"), sq(ft.Name), sb(ft.IsSum), sb(ft.IsInterface), sl(derives...), sl(vars...))
}

func decodeForeignType(l *sexprList) (ForeignType, error) {
	name, err := l.strAt(1)
	if err != nil {
		return ForeignType{}, err
	}
	isSum, err := l.boolAt(2)
	if err != nil {
		return ForeignType{}, err
	}
	isInterface, err := l.boolAt(3)
	if err != nil {
		return ForeignType{}, err
	}
	dl, err := l.listAt(4)
	if err != nil {
		return ForeignType{}, err
	}
	derives, err := atomStrings(dl)
	if err != nil {
		return ForeignType{}, err
	}
	vl, err := l.listAt(5)
	if err != nil {
		return ForeignType{}, err
	}
	var vars []Variant
	for _, it := range vl.items {
		v, err := decodeVariant(it)
		if err != nil {
			return ForeignType{}, err
		}
		vars = append(vars, v)
	}
	return ForeignType{Name: name, IsSum: isSum, IsInterface: isInterface, Derives: derives, Variants: vars}, nil
}

func encodeExport(e ExportLevel) sexpr {
	switch e {
	case External:
		return sa("external")
	case Internal:
		return sa("internal")
	default:
		return sa("file")
	}
}

func decodeExport(s string) ExportLevel {
	switch s {
	case "external":
		return External
	case "internal":
		return Internal
	default:
		return FilePrivate
	}
}

func encodeRecv(r Receiver) sexpr {
	switch r {
	case RecvRef:
		return sa("ref")
	case RecvRefMut:
		return sa("refmut")
	default:
		return sa("val")
	}
}

func decodeRecv(s string) Receiver {
	switch s {
	case "ref":
		return RecvRef
	case "refmut":
		return RecvRefMut
	default:
		return RecvValue
	}
}

func encodeTypeParams(tps []TypeParam) sexpr {
	items := make([]sexpr, len(tps))
	for i, tp := range tps {
		bs := make([]sexpr, len(tp.Bounds))
		for j, b := range tp.Bounds {
			bs[j] = encodeType(b)
		}
		items[i] = sl(sa(tp.Name), sl(bs...))
	}
	return sl(items...)
}

func decodeTypeParams(s sexpr) ([]TypeParam, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]TypeParam, len(l.items))
	for i, it := range l.items {
		el, err := asList(it)
		if err != nil {
			return nil, err
		}
		name, err := el.atomAt(0)
		if err != nil {
			return nil, err
		}
		bl, err := el.listAt(1)
		if err != nil {
			return nil, err
		}
		var bounds []*types.Con
		for _, bit := range bl.items {
			bt, err := decodeType(bit)
			if err != nil {
				return nil, err
			}
			con, ok := bt.(*types.Con)
			if !ok {
				return nil, fmt.Errorf("core sexpr: expected Con bound, got %s", bt)
			}
			bounds = append(bounds, con)
		}
		out[i] = TypeParam{Name: name, Bounds: bounds}
	}
	return out, nil
}

func encodeParams(ps []Param) sexpr {
	items := make([]sexpr, len(ps))
	for i, p := range ps {
		items[i] = sl(sa(p.Name), encodeType(p.Ty))
	}
	return sl(items...)
}

func decodeParams(s sexpr) ([]Param, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]Param, len(l.items))
	for i, it := range l.items {
		el, err := asList(it)
		if err != nil {
			return nil, err
		}
		name, err := el.atomAt(0)
		if err != nil {
			return nil, err
		}
		ty, err := decodeTypeAt(el, 1)
		if err != nil {
			return nil, err
		}
		out[i] = Param{Name: name, Ty: ty}
	}
	return out, nil
}

func encodeFields(fs []Field) sexpr {
	items := make([]sexpr, len(fs))
	for i, f := range fs {
		items[i] = sl(sq(f.Name), encodeType(f.Ty))
	}
	return sl(items...)
}

func decodeFields(s sexpr) ([]Field, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]Field, len(l.items))
	for i, it := range l.items {
		el, err := asList(it)
		if err != nil {
			return nil, err
		}
		name, err := el.strAt(0)
		if err != nil {
			return nil, err
		}
		ty, err := decodeTypeAt(el, 1)
		if err != nil {
			return nil, err
		}
		out[i] = Field{Name: name, Ty: ty}
	}
	return out, nil
}

func encodeVariant(v Variant) sexpr {
	return sl(sa("variant"), sa(v.Name), sb(v.IsRecord), encodeFields(v.Fields))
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
	isRec, err := l.boolAt(2)
	if err != nil {
		return Variant{}, err
	}
	fsForm, err := l.at(3)
	if err != nil {
		return Variant{}, err
	}
	fs, err := decodeFields(fsForm)
	if err != nil {
		return Variant{}, err
	}
	return Variant{Name: name, IsRecord: isRec, Fields: fs}, nil
}

func encodeDecl(d Decl) sexpr {
	switch d := d.(type) {
	case *FnDecl:
		return sl(sa("fn"), sq(d.Stem), encodeExport(d.Export), sa(d.Name),
			encodeTypeParams(d.TypeParams), encodeParams(d.Params), encodeType(d.Result), encodeBlock(d.Body))
	case *TypeDecl:
		derives := make([]sexpr, len(d.Derives))
		for i, dv := range d.Derives {
			derives[i] = sa(dv)
		}
		return sl(sa("type"), sq(d.Stem), encodeExport(d.Export), sa(d.Name),
			encodeTypeParams(d.TypeParams), encodeTypeBody(d.Body), sl(derives...))
	case *InterfaceDecl:
		embs := make([]sexpr, len(d.Embeds))
		for i, em := range d.Embeds {
			embs[i] = encodeType(em)
		}
		sigs := make([]sexpr, len(d.Methods))
		for i, ms := range d.Methods {
			sigs[i] = sl(sa("sig"), sa(ms.Name), encodeRecv(ms.Recv), encodeParams(ms.Params), encodeType(ms.Result))
		}
		return sl(sa("interface"), sq(d.Stem), encodeExport(d.Export), sa(d.Name),
			encodeTypeParams(d.TypeParams), sl(embs...), sl(sigs...))
	case *ImplDecl:
		ms := make([]sexpr, len(d.Methods))
		for i, m := range d.Methods {
			ms[i] = sl(sa("method"), encodeExport(m.Export), sa(m.Name), encodeRecv(m.Recv),
				encodeType(m.RecvType), encodeTypeParams(m.TypeParams), encodeParams(m.Params),
				encodeType(m.Result), encodeBlock(m.Body))
		}
		return sl(sa("impl"), sq(d.Stem), sa(d.Type), sl(ms...))
	case *AliasDecl:
		return sl(sa("alias"), sq(d.Stem), encodeExport(d.Export), sa(d.Name),
			encodeTypeParams(d.TypeParams), encodeType(d.Target))
	case *ReexportDecl:
		return sl(sa("reexport"), sq(d.Stem), encodeExport(d.Export), sa(d.Name), encodeExpr(d.Target))
	default:
		return sl(sa("unknown-decl"))
	}
}

func decodeDecl(l *sexprList) (Decl, error) {
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	switch head {
	case "fn":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		exp, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		name, err := l.atomAt(3)
		if err != nil {
			return nil, err
		}
		tpsForm, err := l.at(4)
		if err != nil {
			return nil, err
		}
		tps, err := decodeTypeParams(tpsForm)
		if err != nil {
			return nil, err
		}
		psForm, err := l.at(5)
		if err != nil {
			return nil, err
		}
		ps, err := decodeParams(psForm)
		if err != nil {
			return nil, err
		}
		res, err := decodeTypeAt(l, 6)
		if err != nil {
			return nil, err
		}
		bForm, err := l.at(7)
		if err != nil {
			return nil, err
		}
		body, err := decodeBlock(bForm)
		if err != nil {
			return nil, err
		}
		return &FnDecl{Stemmed: Stemmed{Stem: stem}, Export: decodeExport(exp), Name: name, TypeParams: tps, Params: ps, Result: res, Body: body}, nil
	case "type":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		exp, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		name, err := l.atomAt(3)
		if err != nil {
			return nil, err
		}
		tpsForm, err := l.at(4)
		if err != nil {
			return nil, err
		}
		tps, err := decodeTypeParams(tpsForm)
		if err != nil {
			return nil, err
		}
		tbForm, err := l.at(5)
		if err != nil {
			return nil, err
		}
		tb, err := decodeTypeBody(tbForm)
		if err != nil {
			return nil, err
		}
		dl, err := l.listAt(6)
		if err != nil {
			return nil, err
		}
		derives, err := atomStrings(dl)
		if err != nil {
			return nil, err
		}
		return &TypeDecl{Stemmed: Stemmed{Stem: stem}, Export: decodeExport(exp), Name: name, TypeParams: tps, Body: tb, Derives: derives}, nil
	case "interface":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		exp, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		name, err := l.atomAt(3)
		if err != nil {
			return nil, err
		}
		tpsForm, err := l.at(4)
		if err != nil {
			return nil, err
		}
		tps, err := decodeTypeParams(tpsForm)
		if err != nil {
			return nil, err
		}
		el, err := l.listAt(5)
		if err != nil {
			return nil, err
		}
		embs, err := decodeTypes(el.items)
		if err != nil {
			return nil, err
		}
		slList, err := l.listAt(6)
		if err != nil {
			return nil, err
		}
		var sigs []MethodSig
		for _, it := range slList.items {
			ml, err := asList(it)
			if err != nil {
				return nil, err
			}
			mname, err := ml.atomAt(1)
			if err != nil {
				return nil, err
			}
			rstr, err := ml.atomAt(2)
			if err != nil {
				return nil, err
			}
			pf, err := ml.at(3)
			if err != nil {
				return nil, err
			}
			ps, err := decodeParams(pf)
			if err != nil {
				return nil, err
			}
			res, err := decodeTypeAt(ml, 4)
			if err != nil {
				return nil, err
			}
			sigs = append(sigs, MethodSig{Name: mname, Recv: decodeRecv(rstr), Params: ps, Result: res})
		}
		return &InterfaceDecl{Stemmed: Stemmed{Stem: stem}, Export: decodeExport(exp), Name: name, TypeParams: tps, Embeds: embs, Methods: sigs}, nil
	case "impl":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		ty, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		mlList, err := l.listAt(3)
		if err != nil {
			return nil, err
		}
		var ms []Method
		for _, it := range mlList.items {
			ml, err := asList(it)
			if err != nil {
				return nil, err
			}
			exp, err := ml.atomAt(1)
			if err != nil {
				return nil, err
			}
			mname, err := ml.atomAt(2)
			if err != nil {
				return nil, err
			}
			rstr, err := ml.atomAt(3)
			if err != nil {
				return nil, err
			}
			recvTy, err := decodeTypeAt(ml, 4)
			if err != nil {
				return nil, err
			}
			tpsF, err := ml.at(5)
			if err != nil {
				return nil, err
			}
			tps, err := decodeTypeParams(tpsF)
			if err != nil {
				return nil, err
			}
			psF, err := ml.at(6)
			if err != nil {
				return nil, err
			}
			ps, err := decodeParams(psF)
			if err != nil {
				return nil, err
			}
			res, err := decodeTypeAt(ml, 7)
			if err != nil {
				return nil, err
			}
			bf, err := ml.at(8)
			if err != nil {
				return nil, err
			}
			body, err := decodeBlock(bf)
			if err != nil {
				return nil, err
			}
			ms = append(ms, Method{Export: decodeExport(exp), Name: mname, Recv: decodeRecv(rstr), RecvType: recvTy, TypeParams: tps, Params: ps, Result: res, Body: body})
		}
		return &ImplDecl{Stemmed: Stemmed{Stem: stem}, Type: ty, Methods: ms}, nil
	case "alias":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		exp, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		name, err := l.atomAt(3)
		if err != nil {
			return nil, err
		}
		tpsF, err := l.at(4)
		if err != nil {
			return nil, err
		}
		tps, err := decodeTypeParams(tpsF)
		if err != nil {
			return nil, err
		}
		target, err := decodeTypeAt(l, 5)
		if err != nil {
			return nil, err
		}
		return &AliasDecl{Stemmed: Stemmed{Stem: stem}, Export: decodeExport(exp), Name: name, TypeParams: tps, Target: target}, nil
	case "reexport":
		stem, err := l.strAt(1)
		if err != nil {
			return nil, err
		}
		exp, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		name, err := l.atomAt(3)
		if err != nil {
			return nil, err
		}
		tf, err := l.at(4)
		if err != nil {
			return nil, err
		}
		target, err := decodeExpr(tf)
		if err != nil {
			return nil, err
		}
		return &ReexportDecl{Stemmed: Stemmed{Stem: stem}, Export: decodeExport(exp), Name: name, Target: target}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown decl %q", head)
	}
}

func encodeTypeBody(tb TypeBody) sexpr {
	switch tb := tb.(type) {
	case *SumBody:
		vs := make([]sexpr, len(tb.Variants))
		for i, v := range tb.Variants {
			vs[i] = encodeVariant(v)
		}
		return sl(sa("sum"), sl(vs...))
	case *RecordBody:
		return sl(sa("record"), encodeFields(tb.Fields))
	case *NewtypeBody:
		return sl(sa("newtype"), encodeType(tb.Type))
	default:
		return sl(sa("unknown-body"))
	}
}

func decodeTypeBody(s sexpr) (TypeBody, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	switch head {
	case "sum":
		vl, err := l.listAt(1)
		if err != nil {
			return nil, err
		}
		var vs []Variant
		for _, it := range vl.items {
			v, err := decodeVariant(it)
			if err != nil {
				return nil, err
			}
			vs = append(vs, v)
		}
		return &SumBody{Variants: vs}, nil
	case "record":
		ff, err := l.at(1)
		if err != nil {
			return nil, err
		}
		fs, err := decodeFields(ff)
		if err != nil {
			return nil, err
		}
		return &RecordBody{Fields: fs}, nil
	case "newtype":
		ty, err := decodeTypeAt(l, 1)
		if err != nil {
			return nil, err
		}
		return &NewtypeBody{Type: ty}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown type body %q", head)
	}
}

func encodeSymbol(sym Symbol) sexpr {
	var k string
	switch sym.Kind {
	case SymLocal:
		k = "local"
	case SymParam:
		k = "param"
	case SymTopFn:
		k = "topfn"
	case SymCtor:
		k = "ctor"
	case SymBuiltin:
		k = "builtin"
	case SymCrossPkg:
		k = "crosspkg"
	case SymForeign:
		k = "foreign"
	default:
		k = "unknown"
	}
	return sl(sa("sym"), sa(k), sq(sym.Module), sq(sym.Stem), sq(sym.Name))
}

func decodeSymbol(s sexpr) (Symbol, error) {
	l, err := asList(s)
	if err != nil {
		return Symbol{}, err
	}
	ks, err := l.atomAt(1)
	if err != nil {
		return Symbol{}, err
	}
	mod, err := l.strAt(2)
	if err != nil {
		return Symbol{}, err
	}
	stem, err := l.strAt(3)
	if err != nil {
		return Symbol{}, err
	}
	name, err := l.strAt(4)
	if err != nil {
		return Symbol{}, err
	}
	var kind SymbolKind
	switch ks {
	case "local":
		kind = SymLocal
	case "param":
		kind = SymParam
	case "topfn":
		kind = SymTopFn
	case "ctor":
		kind = SymCtor
	case "builtin":
		kind = SymBuiltin
	case "crosspkg":
		kind = SymCrossPkg
	case "foreign":
		kind = SymForeign
	default:
		kind = SymUnknown
	}
	return Symbol{Module: mod, Stem: stem, Name: name, Kind: kind}, nil
}

func encodeConRef(cr ConRef) sexpr {
	return sl(sa("conref"), sq(cr.Module), sq(cr.Ty), sq(cr.Variant))
}

func decodeConRef(s sexpr) (ConRef, error) {
	l, err := asList(s)
	if err != nil {
		return ConRef{}, err
	}
	mod, err := l.strAt(1)
	if err != nil {
		return ConRef{}, err
	}
	ty, err := l.strAt(2)
	if err != nil {
		return ConRef{}, err
	}
	v, err := l.strAt(3)
	if err != nil {
		return ConRef{}, err
	}
	return ConRef{Module: mod, Ty: ty, Variant: v}, nil
}

func encodeTypeArgs(ta TypeArgs) sexpr {
	if ta.Elided {
		return sa("elided")
	}
	return sl(encodeTypes(ta.Args)...)
}

func decodeTypeArgs(s sexpr) (TypeArgs, error) {
	if a, ok := s.(*sexprAtom); ok && a.text == "elided" {
		return Elided, nil
	}
	l, err := asList(s)
	if err != nil {
		return TypeArgs{}, err
	}
	args, err := decodeTypes(l.items)
	if err != nil {
		return TypeArgs{}, err
	}
	return TypeArgs{Args: args}, nil
}

func encodeValue(v Value) sexpr {
	switch v.Kind {
	case LitInt:
		return sl(sa("int"), sa(strconv.FormatUint(v.Int, 10)))
	case LitFloat:
		return sl(sa("float"), sa(strconv.FormatFloat(v.Float, 'g', -1, 64)))
	case LitString:
		return sl(sa("str"), sq(v.Str))
	case LitByte:
		return sl(sa("byte"), sa(strconv.FormatUint(v.Int, 10)))
	case LitBool:
		return sl(sa("bool"), sb(v.Bool))
	default:
		return sl(sa("unit"))
	}
}

func decodeValue(s sexpr) (Value, error) {
	l, err := asList(s)
	if err != nil {
		return Value{}, err
	}
	k, err := l.head()
	if err != nil {
		return Value{}, err
	}
	switch k {
	case "int":
		as, err := l.atomAt(1)
		if err != nil {
			return Value{}, err
		}
		n, err := strconv.ParseUint(as, 10, 64)
		if err != nil {
			return Value{}, err
		}
		return IntValue(n), nil
	case "float":
		as, err := l.atomAt(1)
		if err != nil {
			return Value{}, err
		}
		f, err := strconv.ParseFloat(as, 64)
		if err != nil {
			return Value{}, err
		}
		return FloatValue(f), nil
	case "str":
		st, err := l.strAt(1)
		if err != nil {
			return Value{}, err
		}
		return StringValue(st), nil
	case "byte":
		as, err := l.atomAt(1)
		if err != nil {
			return Value{}, err
		}
		n, err := strconv.ParseUint(as, 10, 8)
		if err != nil {
			return Value{}, err
		}
		return ByteValue(byte(n)), nil
	case "bool":
		b, err := l.boolAt(1)
		if err != nil {
			return Value{}, err
		}
		return BoolValue(b), nil
	case "unit":
		return UnitValue(), nil
	default:
		return Value{}, fmt.Errorf("core sexpr: unknown value kind %q", k)
	}
}

var binOpNames = [...]string{
	Add: "+", Sub: "-", Mul: "*", Quo: "/", Rem: "%",
	Eq: "==", Ne: "!=", Lt: "<", Le: "<=", Gt: ">", Ge: ">=",
	And: "&&", Or: "||",
	BitAnd: "&", BitOr: "|", BitXor: "^", Shl: "<<", Shr: ">>",
}

var unOpNames = [...]string{Neg: "-", Not: "!", Deref: "*", Ref: "&"}

func decodeBinOp(s string) (BinOp, error) {
	for i, name := range binOpNames {
		if name == s {
			return BinOp(i), nil
		}
	}
	return 0, fmt.Errorf("core sexpr: unknown binop %q", s)
}

func decodeUnOp(s string) (UnOp, error) {
	for i, name := range unOpNames {
		if name == s {
			return UnOp(i), nil
		}
	}
	return 0, fmt.Errorf("core sexpr: unknown unop %q", s)
}

func encodeOptExpr(e Expr) sexpr {
	if e == nil {
		return sa("#f")
	}
	return encodeExpr(e)
}

func decodeOptExpr(s sexpr) (Expr, error) {
	if a, ok := s.(*sexprAtom); ok && a.text == "#f" {
		return nil, nil
	}
	return decodeExpr(s)
}

func encodeBlock(b *Block) sexpr {
	if b == nil {
		return sa("#f")
	}
	stmts := make([]sexpr, len(b.Stmts))
	for i, st := range b.Stmts {
		stmts[i] = encodeStmt(st)
	}
	return sl(sa("block"), encodeType(b.T), sl(stmts...), encodeOptExpr(b.Result))
}

func decodeBlock(s sexpr) (*Block, error) {
	if a, ok := s.(*sexprAtom); ok && a.text == "#f" {
		return nil, nil
	}
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	ty, err := decodeTypeAt(l, 1)
	if err != nil {
		return nil, err
	}
	stl, err := l.listAt(2)
	if err != nil {
		return nil, err
	}
	var stmts []Stmt
	for _, it := range stl.items {
		st, err := decodeStmt(it)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, st)
	}
	rf, err := l.at(3)
	if err != nil {
		return nil, err
	}
	res, err := decodeOptExpr(rf)
	if err != nil {
		return nil, err
	}
	return &Block{Typed: Typed{T: ty}, Stmts: stmts, Result: res}, nil
}

func encodeStmt(s Stmt) sexpr {
	switch s := s.(type) {
	case *Let:
		return sl(sa("let"), sb(s.Mut), encodePat(s.Pat), encodeExpr(s.Init))
	case *Assign:
		return sl(sa("assign"), encodeExpr(s.LValue), encodeExpr(s.Value))
	case *ExprStmt:
		return sl(sa("expr-stmt"), encodeExpr(s.X))
	default:
		return sl(sa("unknown-stmt"))
	}
}

func decodeStmt(s sexpr) (Stmt, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	switch head {
	case "let":
		mut, err := l.boolAt(1)
		if err != nil {
			return nil, err
		}
		pf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		pat, err := decodePat(pf)
		if err != nil {
			return nil, err
		}
		inf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		init, err := decodeExpr(inf)
		if err != nil {
			return nil, err
		}
		return &Let{Mut: mut, Pat: pat, Init: init}, nil
	case "assign":
		lf, err := l.at(1)
		if err != nil {
			return nil, err
		}
		lv, err := decodeExpr(lf)
		if err != nil {
			return nil, err
		}
		vf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		val, err := decodeExpr(vf)
		if err != nil {
			return nil, err
		}
		return &Assign{LValue: lv, Value: val}, nil
	case "expr-stmt":
		xf, err := l.at(1)
		if err != nil {
			return nil, err
		}
		x, err := decodeExpr(xf)
		if err != nil {
			return nil, err
		}
		return &ExprStmt{X: x}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown stmt %q", head)
	}
}

func encodeFieldInits(fs []FieldInit) sexpr {
	items := make([]sexpr, len(fs))
	for i, f := range fs {
		u := "none"
		switch f.Unopt {
		case UnoptPtr:
			u = "ptr"
		case UnoptPtrSlice:
			u = "ptrslice"
		case UnoptVal:
			u = "val"
		}
		items[i] = sl(sq(f.Name), sq(f.GoName), sa(u), encodeExpr(f.Value))
	}
	return sl(items...)
}

func decodeFieldInits(s sexpr) ([]FieldInit, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]FieldInit, len(l.items))
	for i, it := range l.items {
		el, err := asList(it)
		if err != nil {
			return nil, err
		}
		name, err := el.strAt(0)
		if err != nil {
			return nil, err
		}
		gn, err := el.strAt(1)
		if err != nil {
			return nil, err
		}
		us, err := el.atomAt(2)
		if err != nil {
			return nil, err
		}
		vf, err := el.at(3)
		if err != nil {
			return nil, err
		}
		val, err := decodeExpr(vf)
		if err != nil {
			return nil, err
		}
		var u FieldUnopt
		switch us {
		case "ptr":
			u = UnoptPtr
		case "ptrslice":
			u = UnoptPtrSlice
		case "val":
			u = UnoptVal
		}
		out[i] = FieldInit{Name: name, GoName: gn, Unopt: u, Value: val}
	}
	return out, nil
}

func encodeExprs(es []Expr) sexpr {
	items := make([]sexpr, len(es))
	for i, e := range es {
		items[i] = encodeExpr(e)
	}
	return sl(items...)
}

func decodeExprs(s sexpr) ([]Expr, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]Expr, len(l.items))
	for i, it := range l.items {
		e, err := decodeExpr(it)
		if err != nil {
			return nil, err
		}
		out[i] = e
	}
	return out, nil
}

func encodeExpr(e Expr) sexpr {
	ty := encodeType(e.Ty())
	switch e := e.(type) {
	case *Var:
		return sl(sa("var-expr"), ty, encodeSymbol(e.Sym), encodeTypeArgs(e.TyArgs))
	case *Lit:
		return sl(sa("lit"), ty, encodeValue(e.Value))
	case *Tuple:
		return sl(sa("tuple"), ty, encodeExprs(e.Elems))
	case *SliceLit:
		return sl(sa("slice-lit"), ty, encodeExprs(e.Elems), encodeOptExpr(e.Tail))
	case *Slice:
		return sl(sa("slice-range"), ty, encodeExpr(e.Recv), encodeOptExpr(e.Lo), encodeOptExpr(e.Hi), sb(e.Inclusive))
	case *Unary:
		return sl(sa("unary"), ty, sa(unOpNames[e.Op]), encodeExpr(e.X))
	case *Binary:
		return sl(sa("binary"), ty, sa(binOpNames[e.Op]), encodeExpr(e.L), encodeExpr(e.R))
	case *App:
		return sl(sa("app"), ty, encodeExpr(e.Fn), encodeExprs(e.Args), encodeTypeArgs(e.TyArgs))
	case *Dispatch:
		return sl(sa("dispatch"), ty, encodeExpr(e.Recv), sq(e.Method), encodeExprs(e.Args), encodeTypeArgs(e.TyArgs))
	case *Index:
		return sl(sa("index"), ty, encodeExpr(e.Recv), encodeExpr(e.Index))
	case *Select:
		return sl(sa("select"), ty, encodeExpr(e.Recv), sq(e.Name), sq(e.GoName))
	case *TupleField:
		return sl(sa("tfield"), ty, encodeExpr(e.Recv), si(e.Index))
	case *Lam:
		return sl(sa("lam"), ty, encodeParams(e.Params), encodeExpr(e.Body))
	case *Match:
		arms := make([]sexpr, len(e.Arms))
		for i, a := range e.Arms {
			arms[i] = sl(sa("arm"), encodePat(a.Pat), encodeOptExpr(a.Guard), encodeExpr(a.Body))
		}
		return sl(sa("match"), ty, encodeExpr(e.Scrutinee), sl(arms...))
	case *If:
		return sl(sa("if"), ty, encodeExpr(e.Cond), encodeExpr(e.Then), encodeExpr(e.Else))
	case *Con:
		return sl(sa("con-expr"), ty, encodeConRef(e.Con), encodeExprs(e.Args))
	case *Record:
		return sl(sa("record-expr"), ty, encodeFieldInits(e.Fields))
	case *RecordUpd:
		return sl(sa("record-upd"), ty, encodeExpr(e.Base), encodeFieldInits(e.Fields))
	case *Downcast:
		return sl(sa("downcast"), ty, encodeType(e.Target), encodeExpr(e.X))
	case *Coerce:
		return sl(sa("coerce"), ty, encodeExpr(e.X))
	case *ForeignCall:
		return sl(sa("foreign-call"), ty, sq(e.Path), sq(e.Sel), encodeOptExpr(e.Recv), sq(e.GoName), encodeExprs(e.Args), sb(e.Variadic))
	case *Block:
		return encodeBlock(e)
	default:
		return sl(sa("unknown-expr"), ty)
	}
}

func decodeExpr(s sexpr) (Expr, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	if head == "block" {
		return decodeBlock(s)
	}
	ty, err := decodeTypeAt(l, 1)
	if err != nil {
		return nil, err
	}
	typed := Typed{T: ty}
	switch head {
	case "var-expr":
		sf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		sym, err := decodeSymbol(sf)
		if err != nil {
			return nil, err
		}
		taf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		ta, err := decodeTypeArgs(taf)
		if err != nil {
			return nil, err
		}
		return &Var{Typed: typed, Sym: sym, TyArgs: ta}, nil
	case "lit":
		vf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		val, err := decodeValue(vf)
		if err != nil {
			return nil, err
		}
		return &Lit{Typed: typed, Value: val}, nil
	case "tuple":
		ef, err := l.at(2)
		if err != nil {
			return nil, err
		}
		es, err := decodeExprs(ef)
		if err != nil {
			return nil, err
		}
		return &Tuple{Typed: typed, Elems: es}, nil
	case "slice-lit":
		ef, err := l.at(2)
		if err != nil {
			return nil, err
		}
		es, err := decodeExprs(ef)
		if err != nil {
			return nil, err
		}
		tf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		tail, err := decodeOptExpr(tf)
		if err != nil {
			return nil, err
		}
		return &SliceLit{Typed: typed, Elems: es, Tail: tail}, nil
	case "slice-range":
		rf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		recv, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		lof, err := l.at(3)
		if err != nil {
			return nil, err
		}
		lo, err := decodeOptExpr(lof)
		if err != nil {
			return nil, err
		}
		hif, err := l.at(4)
		if err != nil {
			return nil, err
		}
		hi, err := decodeOptExpr(hif)
		if err != nil {
			return nil, err
		}
		inc, err := l.boolAt(5)
		if err != nil {
			return nil, err
		}
		return &Slice{Typed: typed, Recv: recv, Lo: lo, Hi: hi, Inclusive: inc}, nil
	case "unary":
		ops, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		op, err := decodeUnOp(ops)
		if err != nil {
			return nil, err
		}
		xf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		x, err := decodeExpr(xf)
		if err != nil {
			return nil, err
		}
		return &Unary{Typed: typed, Op: op, X: x}, nil
	case "binary":
		ops, err := l.atomAt(2)
		if err != nil {
			return nil, err
		}
		op, err := decodeBinOp(ops)
		if err != nil {
			return nil, err
		}
		lf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		le, err := decodeExpr(lf)
		if err != nil {
			return nil, err
		}
		rf, err := l.at(4)
		if err != nil {
			return nil, err
		}
		re, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		return &Binary{Typed: typed, Op: op, L: le, R: re}, nil
	case "app":
		ff, err := l.at(2)
		if err != nil {
			return nil, err
		}
		fn, err := decodeExpr(ff)
		if err != nil {
			return nil, err
		}
		af, err := l.at(3)
		if err != nil {
			return nil, err
		}
		args, err := decodeExprs(af)
		if err != nil {
			return nil, err
		}
		taf, err := l.at(4)
		if err != nil {
			return nil, err
		}
		ta, err := decodeTypeArgs(taf)
		if err != nil {
			return nil, err
		}
		return &App{Typed: typed, Fn: fn, Args: args, TyArgs: ta}, nil
	case "dispatch":
		rf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		recv, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		m, err := l.strAt(3)
		if err != nil {
			return nil, err
		}
		af, err := l.at(4)
		if err != nil {
			return nil, err
		}
		args, err := decodeExprs(af)
		if err != nil {
			return nil, err
		}
		taf, err := l.at(5)
		if err != nil {
			return nil, err
		}
		ta, err := decodeTypeArgs(taf)
		if err != nil {
			return nil, err
		}
		return &Dispatch{Typed: typed, Recv: recv, Method: m, Args: args, TyArgs: ta}, nil
	case "index":
		rf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		recv, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		ixf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		idx, err := decodeExpr(ixf)
		if err != nil {
			return nil, err
		}
		return &Index{Typed: typed, Recv: recv, Index: idx}, nil
	case "select":
		rf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		recv, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		name, err := l.strAt(3)
		if err != nil {
			return nil, err
		}
		gn, err := l.strAt(4)
		if err != nil {
			return nil, err
		}
		return &Select{Typed: typed, Recv: recv, Name: name, GoName: gn}, nil
	case "tfield":
		rf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		recv, err := decodeExpr(rf)
		if err != nil {
			return nil, err
		}
		idx, err := l.intAt(3)
		if err != nil {
			return nil, err
		}
		return &TupleField{Typed: typed, Recv: recv, Index: idx}, nil
	case "lam":
		pf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		ps, err := decodeParams(pf)
		if err != nil {
			return nil, err
		}
		bf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		body, err := decodeExpr(bf)
		if err != nil {
			return nil, err
		}
		return &Lam{Typed: typed, Params: ps, Body: body}, nil
	case "match":
		sf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		scrut, err := decodeExpr(sf)
		if err != nil {
			return nil, err
		}
		al, err := l.listAt(3)
		if err != nil {
			return nil, err
		}
		var arms []MatchArm
		for _, it := range al.items {
			aml, err := asList(it)
			if err != nil {
				return nil, err
			}
			pf, err := aml.at(1)
			if err != nil {
				return nil, err
			}
			pat, err := decodePat(pf)
			if err != nil {
				return nil, err
			}
			gf, err := aml.at(2)
			if err != nil {
				return nil, err
			}
			guard, err := decodeOptExpr(gf)
			if err != nil {
				return nil, err
			}
			bf, err := aml.at(3)
			if err != nil {
				return nil, err
			}
			body, err := decodeExpr(bf)
			if err != nil {
				return nil, err
			}
			arms = append(arms, MatchArm{Pat: pat, Guard: guard, Body: body})
		}
		return &Match{Typed: typed, Scrutinee: scrut, Arms: arms}, nil
	case "if":
		cf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		cond, err := decodeExpr(cf)
		if err != nil {
			return nil, err
		}
		tf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		th, err := decodeExpr(tf)
		if err != nil {
			return nil, err
		}
		ef, err := l.at(4)
		if err != nil {
			return nil, err
		}
		el, err := decodeExpr(ef)
		if err != nil {
			return nil, err
		}
		return &If{Typed: typed, Cond: cond, Then: th, Else: el}, nil
	case "con-expr":
		cf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		cr, err := decodeConRef(cf)
		if err != nil {
			return nil, err
		}
		af, err := l.at(3)
		if err != nil {
			return nil, err
		}
		args, err := decodeExprs(af)
		if err != nil {
			return nil, err
		}
		return &Con{Typed: typed, Con: cr, Args: args}, nil
	case "record-expr":
		ff, err := l.at(2)
		if err != nil {
			return nil, err
		}
		fs, err := decodeFieldInits(ff)
		if err != nil {
			return nil, err
		}
		return &Record{Typed: typed, Fields: fs}, nil
	case "record-upd":
		bf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		base, err := decodeExpr(bf)
		if err != nil {
			return nil, err
		}
		ff, err := l.at(3)
		if err != nil {
			return nil, err
		}
		fs, err := decodeFieldInits(ff)
		if err != nil {
			return nil, err
		}
		return &RecordUpd{Typed: typed, Base: base, Fields: fs}, nil
	case "downcast":
		tg, err := decodeTypeAt(l, 2)
		if err != nil {
			return nil, err
		}
		xf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		x, err := decodeExpr(xf)
		if err != nil {
			return nil, err
		}
		return &Downcast{Typed: typed, Target: tg, X: x}, nil
	case "coerce":
		xf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		x, err := decodeExpr(xf)
		if err != nil {
			return nil, err
		}
		return &Coerce{Typed: typed, X: x}, nil
	case "foreign-call":
		path, err := l.strAt(2)
		if err != nil {
			return nil, err
		}
		sel, err := l.strAt(3)
		if err != nil {
			return nil, err
		}
		rf, err := l.at(4)
		if err != nil {
			return nil, err
		}
		recv, err := decodeOptExpr(rf)
		if err != nil {
			return nil, err
		}
		gn, err := l.strAt(5)
		if err != nil {
			return nil, err
		}
		af, err := l.at(6)
		if err != nil {
			return nil, err
		}
		args, err := decodeExprs(af)
		if err != nil {
			return nil, err
		}
		vari, err := l.boolAt(7)
		if err != nil {
			return nil, err
		}
		return &ForeignCall{Typed: typed, Path: path, Sel: sel, Recv: recv, GoName: gn, Args: args, Variadic: vari}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown expr %q", head)
	}
}

func encodePats(ps []Pattern) sexpr {
	items := make([]sexpr, len(ps))
	for i, p := range ps {
		items[i] = encodePat(p)
	}
	return sl(items...)
}

func decodePats(s sexpr) ([]Pattern, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]Pattern, len(l.items))
	for i, it := range l.items {
		p, err := decodePat(it)
		if err != nil {
			return nil, err
		}
		out[i] = p
	}
	return out, nil
}

func encodePat(p Pattern) sexpr {
	ty := encodeType(p.Ty())
	switch p := p.(type) {
	case *WildcardPat:
		return sl(sa("pwild"), ty)
	case *LitPat:
		return sl(sa("plit"), ty, encodeValue(p.Value))
	case *BindPat:
		return sl(sa("pbind"), ty, sq(p.Name))
	case *ConPat:
		return sl(sa("pcon"), ty, encodeConRef(p.Con), encodePats(p.Args))
	case *RecordPat:
		fs := make([]sexpr, len(p.Fields))
		for i, f := range p.Fields {
			fs[i] = sl(sq(f.Name), encodePat(f.Pat))
		}
		return sl(sa("precord"), ty, sl(fs...))
	case *TuplePat:
		return sl(sa("ptuple"), ty, encodePats(p.Elems))
	case *SlicePat:
		hasRest := p.Rest != nil
		rest := ""
		if p.Rest != nil {
			rest = *p.Rest
		}
		return sl(sa("pslice"), ty, encodePats(p.Elems), sb(hasRest), sq(rest))
	case *OrPat:
		return sl(sa("por"), ty, encodePats(p.Alts))
	case *AsPat:
		return sl(sa("pas"), ty, sq(p.Name), encodePat(p.Pat))
	default:
		return sl(sa("unknown-pat"), ty)
	}
}

func decodePat(s sexpr) (Pattern, error) {
	l, err := asList(s)
	if err != nil {
		return nil, err
	}
	head, err := l.head()
	if err != nil {
		return nil, err
	}
	ty, err := decodeTypeAt(l, 1)
	if err != nil {
		return nil, err
	}
	typed := Typed{T: ty}
	switch head {
	case "pwild":
		return &WildcardPat{Typed: typed}, nil
	case "plit":
		vf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		val, err := decodeValue(vf)
		if err != nil {
			return nil, err
		}
		return &LitPat{Typed: typed, Value: val}, nil
	case "pbind":
		name, err := l.strAt(2)
		if err != nil {
			return nil, err
		}
		return &BindPat{Typed: typed, Name: name}, nil
	case "pcon":
		cf, err := l.at(2)
		if err != nil {
			return nil, err
		}
		cr, err := decodeConRef(cf)
		if err != nil {
			return nil, err
		}
		af, err := l.at(3)
		if err != nil {
			return nil, err
		}
		args, err := decodePats(af)
		if err != nil {
			return nil, err
		}
		return &ConPat{Typed: typed, Con: cr, Args: args}, nil
	case "precord":
		fl, err := l.listAt(2)
		if err != nil {
			return nil, err
		}
		var fs []FieldPat
		for _, it := range fl.items {
			el, err := asList(it)
			if err != nil {
				return nil, err
			}
			name, err := el.strAt(0)
			if err != nil {
				return nil, err
			}
			pf, err := el.at(1)
			if err != nil {
				return nil, err
			}
			sub, err := decodePat(pf)
			if err != nil {
				return nil, err
			}
			fs = append(fs, FieldPat{Name: name, Pat: sub})
		}
		return &RecordPat{Typed: typed, Fields: fs}, nil
	case "ptuple":
		ef, err := l.at(2)
		if err != nil {
			return nil, err
		}
		es, err := decodePats(ef)
		if err != nil {
			return nil, err
		}
		return &TuplePat{Typed: typed, Elems: es}, nil
	case "pslice":
		ef, err := l.at(2)
		if err != nil {
			return nil, err
		}
		es, err := decodePats(ef)
		if err != nil {
			return nil, err
		}
		hr, err := l.boolAt(3)
		if err != nil {
			return nil, err
		}
		rest, err := l.strAt(4)
		if err != nil {
			return nil, err
		}
		var restPtr *string
		if hr {
			r := rest
			restPtr = &r
		}
		return &SlicePat{Typed: typed, Elems: es, Rest: restPtr}, nil
	case "por":
		af, err := l.at(2)
		if err != nil {
			return nil, err
		}
		alts, err := decodePats(af)
		if err != nil {
			return nil, err
		}
		return &OrPat{Typed: typed, Alts: alts}, nil
	case "pas":
		name, err := l.strAt(2)
		if err != nil {
			return nil, err
		}
		pf, err := l.at(3)
		if err != nil {
			return nil, err
		}
		sub, err := decodePat(pf)
		if err != nil {
			return nil, err
		}
		return &AsPat{Typed: typed, Name: name, Pat: sub}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown pattern %q", head)
	}
}

func encodeType(t types.Type) sexpr {
	switch t := t.(type) {
	case *types.Con:
		if len(t.Args) == 0 {
			return sa(t.Name)
		}
		return sl(append([]sexpr{sa("con"), sa(t.Name)}, encodeTypes(t.Args)...)...)
	case *types.Fn:
		return sl(sa("fn"), sl(encodeTypes(t.Params)...), encodeType(t.Result))
	case *types.Tuple:
		return sl(append([]sexpr{sa("tuple")}, encodeTypes(t.Elems)...)...)
	case *types.Ref:
		mut := "imm"
		if t.Mut {
			mut = "mut"
		}
		return sl(sa("ref"), sa(mut), encodeType(t.Elem))
	case *types.Var:
		return sl(sa("var"), sa(t.Name))
	default:
		return sa("Unit")
	}
}

func encodeTypes(ts []types.Type) []sexpr {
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
		args, err := decodeTypes(l.items[2:])
		if err != nil {
			return nil, err
		}
		return &types.Con{Name: name, Args: args}, nil
	case "fn":
		ps, err := l.listAt(1)
		if err != nil {
			return nil, err
		}
		params, err := decodeTypes(ps.items)
		if err != nil {
			return nil, err
		}
		res, err := decodeTypeAt(l, 2)
		if err != nil {
			return nil, err
		}
		return &types.Fn{Params: params, Result: res}, nil
	case "tuple":
		elems, err := decodeTypes(l.items[1:])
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
		return &types.Var{Name: name}, nil
	default:
		return nil, fmt.Errorf("core sexpr: unknown type form %q", head)
	}
}

func decodeTypeAt(l *sexprList, i int) (types.Type, error) {
	form, err := l.at(i)
	if err != nil {
		return nil, err
	}
	return decodeType(form)
}

func decodeTypes(items []sexpr) ([]types.Type, error) {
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
		switch r.s[r.i] {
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
		return nil, fmt.Errorf("core sexpr: unexpected EOF")
	}
	switch r.s[r.i] {
	case '(':
		r.i++
		l := &sexprList{}
		for {
			r.skip()
			if r.eof() {
				return nil, fmt.Errorf("core sexpr: unterminated list")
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
		return nil, fmt.Errorf("core sexpr: unexpected ')'")
	case '"':
		return r.str()
	default:
		return r.atom(), nil
	}
}

func (r *reader) str() (sexpr, error) {
	j := r.i + 1
	for j < len(r.s) {
		if r.s[j] == '\\' {
			j += 2
			continue
		}
		if r.s[j] == '"' {
			break
		}
		j++
	}
	if j >= len(r.s) {
		return nil, fmt.Errorf("core sexpr: unterminated string")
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

func asList(s sexpr) (*sexprList, error) {
	if l, ok := s.(*sexprList); ok {
		return l, nil
	}
	return nil, fmt.Errorf("core sexpr: expected list, got %q", render(s))
}

func asAtomText(s sexpr) (string, error) {
	if a, ok := s.(*sexprAtom); ok {
		return a.text, nil
	}
	return "", fmt.Errorf("core sexpr: expected atom, got %q", render(s))
}

func (l *sexprList) at(i int) (sexpr, error) {
	if i < 0 || i >= len(l.items) {
		return nil, fmt.Errorf("core sexpr: missing element %d in %q", i, render(l))
	}
	return l.items[i], nil
}

func (l *sexprList) head() (string, error) {
	if len(l.items) == 0 {
		return "", fmt.Errorf("core sexpr: empty list")
	}
	return asAtomText(l.items[0])
}

func (l *sexprList) atomAt(i int) (string, error) {
	it, err := l.at(i)
	if err != nil {
		return "", err
	}
	return asAtomText(it)
}

func (l *sexprList) strAt(i int) (string, error) {
	s, err := l.atomAt(i)
	if err != nil {
		return "", err
	}
	return strconv.Unquote(s)
}

func (l *sexprList) boolAt(i int) (bool, error) {
	s, err := l.atomAt(i)
	if err != nil {
		return false, err
	}
	return s == "#t", nil
}

func (l *sexprList) intAt(i int) (int, error) {
	s, err := l.atomAt(i)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

func (l *sexprList) listAt(i int) (*sexprList, error) {
	it, err := l.at(i)
	if err != nil {
		return nil, err
	}
	return asList(it)
}

func atomStrings(l *sexprList) ([]string, error) {
	if len(l.items) == 0 {
		return nil, nil
	}
	out := make([]string, len(l.items))
	for i, it := range l.items {
		s, err := asAtomText(it)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}
