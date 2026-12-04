package surface

import (
	"fmt"
	"strings"
)

// Print renders a Module as a deterministic S-expression — one import/declaration
// per line — for `rei parse` output and golden tests. The shape is stable across
// runs so it can be diffed; it is not part of the language and may change between
// compiler versions.
func Print(m *Module) string {
	var b strings.Builder
	for _, im := range m.Imports {
		b.WriteString(importStr(im))
		b.WriteByte('\n')
	}
	for _, d := range m.Decls {
		b.WriteString(declStr(d))
		b.WriteByte('\n')
	}
	return b.String()
}

// form builds "(head parts…)", skipping empty parts so that empty argument
// lists render as "(call f)" rather than "(call f )".
func form(head string, parts ...string) string {
	var b strings.Builder
	b.WriteByte('(')
	b.WriteString(head)
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(p)
	}
	b.WriteByte(')')
	return b.String()
}

func importStr(im *Import) string {
	if im.Alias != "" {
		return fmt.Sprintf("(import %s as %s)", im.Path, im.Alias)
	}
	return fmt.Sprintf("(import %s)", im.Path)
}

func pubStr(pub bool) string {
	if pub {
		return " pub"
	}
	return ""
}

func declStr(d Decl) string {
	switch d := d.(type) {
	case *FnDecl:
		return fmt.Sprintf("(fn%s %s %s %s%s %s)",
			pubStr(d.Pub), d.Name, paramsStr(d.Params),
			resultStr(d.Result), whereStr(d.Where), blockStr(d.Body))
	case *TypeDecl:
		var b strings.Builder
		fmt.Fprintf(&b, "(type%s %s", pubStr(d.Pub), d.Name)
		if len(d.Params) > 0 {
			fmt.Fprintf(&b, " (tparams %s)", strings.Join(d.Params, " "))
		}
		b.WriteString(whereStr(d.Where))
		fmt.Fprintf(&b, " %s", typeBodyStr(d.Body))
		if len(d.Derives) > 0 {
			fmt.Fprintf(&b, " (derive %s)", strings.Join(d.Derives, " "))
		}
		b.WriteByte(')')
		return b.String()
	case *UsingDecl:
		if d.Value != nil {
			return fmt.Sprintf("(using%s %s %s)", pubStr(d.Pub), d.Name, exprStr(d.Value))
		}
		params := ""
		if len(d.Params) > 0 {
			params = fmt.Sprintf(" (tparams %s)", strings.Join(d.Params, " "))
		}
		return fmt.Sprintf("(using%s %s%s %s)", pubStr(d.Pub), d.Name, params, typeStr(d.Type))
	case *InterfaceDecl:
		var b strings.Builder
		fmt.Fprintf(&b, "(interface%s %s", pubStr(d.Pub), d.Name)
		if len(d.Params) > 0 {
			fmt.Fprintf(&b, " (tparams %s)", strings.Join(d.Params, " "))
		}
		if len(d.Embeds) > 0 {
			es := make([]string, len(d.Embeds))
			for i, e := range d.Embeds {
				es[i] = typeStr(e)
			}
			fmt.Fprintf(&b, " (embeds %s)", strings.Join(es, " "))
		}
		for _, ms := range d.Methods {
			fmt.Fprintf(&b, " (sig %s %s %s %s)", ms.Name, recvStr(ms.Recv), paramsStr(ms.Params), resultStr(ms.Result))
		}
		b.WriteByte(')')
		return b.String()
	case *ImplDecl:
		var b strings.Builder
		fmt.Fprintf(&b, "(impl %s", typeNameStr(*d.Type))
		if len(d.Params) > 0 {
			fmt.Fprintf(&b, " (tparams %s)", strings.Join(d.Params, " "))
		}
		for _, m := range d.Methods {
			fmt.Fprintf(&b, " (method%s %s %s %s %s %s)",
				pubStr(m.Pub), m.Name, recvStr(m.Recv), paramsStr(m.Params),
				resultStr(m.Result), blockStr(m.Body))
		}
		b.WriteByte(')')
		return b.String()
	default:
		return "(?decl)"
	}
}

func recvStr(r Receiver) string {
	switch r {
	case RecvValue:
		return "self"
	case RecvRef:
		return "&self"
	case RecvRefMut:
		return "&mut-self"
	default:
		return "no-self"
	}
}

func paramsStr(ps []*Param) string {
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = fmt.Sprintf("(%s %s)", p.Name, typeStr(p.Type))
	}
	return form("params", parts...)
}

func resultStr(t Type) string { return "(result " + typeStr(t) + ")" }

func whereStr(bs []*Bound) string {
	if len(bs) == 0 {
		return ""
	}
	parts := make([]string, len(bs))
	for i, b := range bs {
		cs := make([]string, len(b.Constraints))
		for j, c := range b.Constraints {
			cs[j] = typeStr(c)
		}
		parts[i] = fmt.Sprintf("(%s %s)", b.Var, strings.Join(cs, "+"))
	}
	return " (where " + strings.Join(parts, " ") + ")"
}

func typeBodyStr(b TypeBody) string {
	switch b := b.(type) {
	case *SumBody:
		parts := make([]string, len(b.Variants))
		for i, v := range b.Variants {
			parts[i] = variantStr(v)
		}
		return "(sum " + strings.Join(parts, " ") + ")"
	case *RecordBody:
		return "(record " + fieldsStr(b.Fields) + ")"
	case *AliasBody:
		return "(alias " + typeStr(b.Type) + ")"
	default:
		return "(?body)"
	}
}

func fieldsStr(fs []*Field) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = fmt.Sprintf("(%s %s)", f.Name, typeStr(f.Type))
	}
	return strings.Join(parts, " ")
}

// variantStr renders an ADT variant: niladic `(variant C)`, positional
// `(variant C T1 T2 …)` (types only), or record `(variant C (record (f1 T1) …))`.
func variantStr(v *Variant) string {
	if len(v.Fields) == 0 {
		return "(variant " + v.Name + ")"
	}
	if v.IsRecord {
		return "(variant " + v.Name + " (record " + fieldsStr(v.Fields) + "))"
	}
	ts := make([]string, len(v.Fields))
	for i, f := range v.Fields {
		ts[i] = typeStr(f.Type)
	}
	return "(variant " + v.Name + " " + strings.Join(ts, " ") + ")"
}

func typeNameStr(tn TypeName) string {
	if tn.Module != "" {
		return tn.Module + "::" + tn.Name
	}
	return tn.Name
}

func typeStr(t Type) string {
	switch t := t.(type) {
	case *NamedType:
		name := t.Name
		if t.Module != "" {
			name = t.Module + "::" + t.Name
		}
		if len(t.Args) == 0 {
			return name
		}
		args := make([]string, len(t.Args))
		for i, a := range t.Args {
			args[i] = typeStr(a)
		}
		return fmt.Sprintf("(%s %s)", name, strings.Join(args, " "))
	case *VarType:
		return t.Name
	case *RefType:
		if t.Mut {
			return "(&mut " + typeStr(t.Elem) + ")"
		}
		return "(& " + typeStr(t.Elem) + ")"
	case *FnType:
		ps := make([]string, len(t.Params))
		for i, p := range t.Params {
			ps[i] = typeStr(p)
		}
		return fmt.Sprintf("(fn-type (%s) %s)", strings.Join(ps, " "), typeStr(t.Result))
	case *TupleType:
		es := make([]string, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = typeStr(e)
		}
		return "(tuple-type " + strings.Join(es, " ") + ")"
	default:
		return "?type"
	}
}

func blockStr(b *Block) string {
	if b == nil {
		return "(block)"
	}
	parts := make([]string, len(b.Stmts))
	for i, s := range b.Stmts {
		parts[i] = stmtStr(s)
	}
	inner := strings.Join(parts, " ")
	// A block whose final statement is an expression but which is Unit-valued
	// (a trailing `;`, SYNTAX.md §9.3) is tagged so `{ e }` and `{ e; }` differ.
	if n := len(b.Stmts); n > 0 && !b.HasValue {
		if _, ok := b.Stmts[n-1].(*ExprStmt); ok {
			return "(block " + inner + " (unit))"
		}
	}
	return "(block " + inner + ")"
}

func stmtStr(s Stmt) string {
	switch s := s.(type) {
	case *LetStmt:
		mut := ""
		if s.Mut {
			mut = " mut"
		}
		ty := ""
		if s.Type != nil {
			ty = " :" + typeStr(s.Type)
		}
		return fmt.Sprintf("(let%s %s%s %s)", mut, patStr(s.Pat), ty, exprStr(s.Init))
	case *UseStmt:
		ps := make([]string, len(s.Pats))
		for i, p := range s.Pats {
			ps[i] = patStr(p)
		}
		return fmt.Sprintf("(use (%s) %s)", strings.Join(ps, " "), exprStr(s.Call))
	case *AssignStmt:
		return fmt.Sprintf("(assign %s %s %s)", s.Op, exprStr(s.LValue), exprStr(s.Value))
	case *Block:
		return blockStr(s)
	case *ExprStmt:
		return exprStr(s.X)
	default:
		return "(?stmt)"
	}
}

func conPathStr(c ConPath) string {
	switch {
	case c.Leading:
		return "." + c.Name
	case c.Type != nil:
		return typeNameStr(*c.Type) + "::" + c.Name
	default:
		return c.Name
	}
}

func exprStr(e Expr) string {
	switch e := e.(type) {
	case *Ident:
		return e.Name
	case *Literal:
		return litStr(e)
	case *Paren:
		return "(paren " + exprStr(e.X) + ")"
	case *Ascription:
		return "(asc " + exprStr(e.X) + " " + typeStr(e.Type) + ")"
	case *Downcast:
		return "(as " + typeStr(e.Type) + " " + exprStr(e.X) + ")"
	case *TupleLit:
		return "(tuple " + exprsStr(e.Elems) + ")"
	case *SliceLit:
		s := "(slice " + exprsStr(e.Elems)
		if e.HasTail {
			s += " (.. " + exprStr(e.Tail) + ")"
		}
		return s + ")"
	case *Unary:
		op := e.Op.String()
		if e.Op == Ref && e.Mut {
			op = "&mut"
		}
		return fmt.Sprintf("(unary %s %s)", op, exprStr(e.X))
	case *Binary:
		return fmt.Sprintf("(binary %s %s %s)", e.Op, exprStr(e.Left), exprStr(e.Right))
	case *Pipe:
		return fmt.Sprintf("(pipe %s %s)", exprStr(e.Left), exprStr(e.Right))
	case *Call:
		return form("call", exprStr(e.Fn), exprsStr(e.Args))
	case *Index:
		return "(index " + exprStr(e.Recv) + " " + exprStr(e.Index) + ")"
	case *SliceExpr:
		op := ".."
		if e.Inclusive {
			op = "..="
		}
		lo := "_"
		if e.Low != nil {
			lo = exprStr(e.Low)
		}
		hi := "_"
		if e.High != nil {
			hi = exprStr(e.High)
		}
		return fmt.Sprintf("(reslice %s %s %s %s)", op, exprStr(e.Recv), lo, hi)
	case *FieldAccess:
		if e.Path {
			return "(path " + exprStr(e.Recv) + " " + e.Name + ")"
		}
		return "(field " + exprStr(e.Recv) + " " + e.Name + ")"
	case *TupleField:
		return fmt.Sprintf("(tfield %s %d)", exprStr(e.Recv), e.Index)
	case *MethodCall:
		if e.Path {
			return form("path-call", exprStr(e.Recv), e.Name, exprsStr(e.Args))
		}
		return form("method", exprStr(e.Recv), e.Name, exprsStr(e.Args))
	case *Closure:
		var b strings.Builder
		b.WriteString("(closure (")
		for i, cp := range e.Params {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(patStr(cp.Pat))
			if cp.Type != nil {
				b.WriteString(":" + typeStr(cp.Type))
			}
		}
		b.WriteString(")")
		if e.Result != nil {
			b.WriteString(" (result " + typeStr(e.Result) + ")")
		}
		b.WriteString(" " + exprStr(e.Body) + ")")
		return b.String()
	case *MatchExpr:
		var b strings.Builder
		b.WriteString("(match " + exprStr(e.Scrutinee))
		for _, a := range e.Arms {
			b.WriteString(" (arm " + patStr(a.Pat))
			if a.Guard != nil {
				b.WriteString(" (if " + exprStr(a.Guard) + ")")
			}
			b.WriteString(" " + exprStr(a.Body) + ")")
		}
		b.WriteByte(')')
		return b.String()
	case *IfExpr:
		var b strings.Builder
		if e.LetExpr != nil {
			b.WriteString("(if-let " + patStr(e.LetPat) + " " + exprStr(e.LetExpr) + " " + blockStr(e.Then))
		} else {
			b.WriteString("(if " + exprStr(e.Cond) + " " + blockStr(e.Then))
		}
		if e.Else != nil {
			b.WriteString(" (else " + exprStr(e.Else) + ")")
		}
		b.WriteByte(')')
		return b.String()
	case *Block:
		return blockStr(e)
	case *UnsafeExpr:
		return "(unsafe " + blockStr(e.Body) + ")"
	case *Constructor:
		if e.Fields != nil {
			return "(con-record " + conPathStr(e.Con) + " " + fieldInitsStr(e.Fields) + ")"
		}
		if e.HasParens {
			return form("con", conPathStr(e.Con), exprsStr(e.Args))
		}
		return form("con", conPathStr(e.Con))
	case *RecordLit:
		return "(record-lit " + typeNameStr(e.Type) + " " + fieldInitsStr(e.Fields) + ")"
	case *RecordUpd:
		return "(record-upd " + exprStr(e.Base) + " " + fieldInitsStr(e.Fields) + ")"
	default:
		return "(?expr)"
	}
}

func fieldPatsStr(fps []*FieldPat) string {
	parts := make([]string, len(fps))
	for i, fp := range fps {
		if fp.Pat == nil {
			parts[i] = "(" + fp.Name + ")"
		} else {
			parts[i] = "(" + fp.Name + " " + patStr(fp.Pat) + ")"
		}
	}
	return strings.Join(parts, " ")
}

func fieldInitsStr(fs []*FieldInit) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		if f.Value == nil {
			parts[i] = "(" + f.Name + ")"
		} else {
			parts[i] = "(" + f.Name + " " + exprStr(f.Value) + ")"
		}
	}
	return strings.Join(parts, " ")
}

func exprsStr(es []Expr) string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = exprStr(e)
	}
	return strings.Join(parts, " ")
}

func litStr(l *Literal) string {
	switch l.Kind {
	case LitInt, LitFloat, LitString, LitByte:
		return "(" + l.Kind.String() + " " + l.Lit + ")"
	case LitUnit:
		return "unit"
	default:
		return "(lit " + l.Lit + ")" // true / false
	}
}

func patStr(p Pattern) string {
	switch p := p.(type) {
	case *WildcardPat:
		return "_"
	case *LitPat:
		return "(plit " + p.Lit + ")"
	case *BindPat:
		return "(bind " + p.Name + ")"
	case *ConPat:
		if p.Fields != nil {
			return "(pcon-record " + conPathStr(p.Con) + " " + fieldPatsStr(p.Fields) + ")"
		}
		var s strings.Builder
		s.WriteString("(pcon " + conPathStr(p.Con))
		for _, a := range p.Args {
			s.WriteString(" " + patStr(a))
		}
		return s.String() + ")"
	case *RecordPat:
		return "(precord " + fieldPatsStr(p.Fields) + ")"
	case *TuplePat:
		parts := make([]string, len(p.Elems))
		for i, e := range p.Elems {
			parts[i] = patStr(e)
		}
		return "(ptuple " + strings.Join(parts, " ") + ")"
	case *SlicePat:
		var b strings.Builder
		b.WriteString("(pslice")
		for _, e := range p.Elems {
			b.WriteString(" " + patStr(e))
		}
		if p.HasRest {
			if p.Rest != "" {
				b.WriteString(" (.. " + p.Rest + ")")
			} else {
				b.WriteString(" ..")
			}
		}
		b.WriteByte(')')
		return b.String()
	case *OrPat:
		parts := make([]string, len(p.Alts))
		for i, a := range p.Alts {
			parts[i] = patStr(a)
		}
		return "(por " + strings.Join(parts, " ") + ")"
	case *AsPat:
		return "(as " + p.Name + " " + patStr(p.Pat) + ")"
	default:
		return "(?pat)"
	}
}
