package ast

import (
	"fmt"
	"strings"
)

// Format pretty-prints a Module back to canonical rei source (the `rei fmt`
// command). Output is re-parseable: expressions are parenthesized only where
// precedence requires it. Two-space indentation; declarations separated by a
// blank line.
func Format(m *Module) string {
	f := &formatter{}
	for _, im := range m.Imports {
		f.line(fmtImport(im))
	}
	if len(m.Imports) > 0 && len(m.Decls) > 0 {
		f.nl()
	}
	for i, d := range m.Decls {
		if i > 0 {
			f.nl()
		}
		f.decl(d)
	}
	return f.b.String()
}

type formatter struct {
	b      strings.Builder
	indent int
}

func (f *formatter) line(s string) {
	f.b.WriteString(strings.Repeat("  ", f.indent))
	f.b.WriteString(s)
	f.b.WriteByte('\n')
}
func (f *formatter) nl() { f.b.WriteByte('\n') }

func fmtImport(im *Import) string {
	if im.Alias != "" {
		return fmt.Sprintf("import %s as %s", im.Path, im.Alias)
	}
	return "import " + im.Path
}

func (f *formatter) decl(d Decl) {
	switch d := d.(type) {
	case *FnDecl:
		f.line(fnHeader(d) + " {")
		f.indent++
		f.blockStmts(d.Body)
		f.indent--
		f.line("}")
	case *TypeDecl:
		f.line(fmtTypeDecl(d))
	case *InterfaceDecl:
		f.line("interface " + d.Name + fmtTypeParams(d.Params) + " {")
		f.indent++
		for _, ms := range d.Methods {
			f.line(fmt.Sprintf("fn %s(%s)%s -> %s", ms.Name, fmtReceiver(ms.Recv, ms.Params), "", fmtType(ms.Result)))
		}
		f.indent--
		f.line("}")
	case *ImplDecl:
		head := "impl "
		if d.Iface != nil {
			head += fmtTypeName(*d.Iface) + " for " + fmtTypeName(*d.Type)
		} else {
			head += fmtTypeName(*d.Type)
		}
		f.line(head + " {")
		f.indent++
		for i, m := range d.Methods {
			if i > 0 {
				f.nl()
			}
			pub := ""
			if m.Pub {
				pub = "pub "
			}
			f.line(fmt.Sprintf("%sfn %s(%s) -> %s%s {", pub, m.Name, fmtReceiver(m.Recv, m.Params), fmtType(m.Result), fmtWhere(m.Where)))
			f.indent++
			f.blockStmts(m.Body)
			f.indent--
			f.line("}")
		}
		f.indent--
		f.line("}")
	}
}

func fnHeader(d *FnDecl) string {
	pub := ""
	if d.Pub {
		pub = "pub "
	}
	params := make([]string, len(d.Params))
	for i, p := range d.Params {
		params[i] = p.Name + ": " + fmtType(p.Type)
	}
	return fmt.Sprintf("%sfn %s(%s) -> %s%s", pub, d.Name, strings.Join(params, ", "), fmtType(d.Result), fmtWhere(d.Where))
}

func fmtReceiver(r Receiver, params []*Param) string {
	var parts []string
	switch r {
	case RecvValue:
		parts = append(parts, "self")
	case RecvRef:
		parts = append(parts, "&self")
	case RecvRefMut:
		parts = append(parts, "&mut self")
	}
	for _, p := range params {
		parts = append(parts, p.Name+": "+fmtType(p.Type))
	}
	return strings.Join(parts, ", ")
}

func fmtWhere(bs []*Bound) string {
	if len(bs) == 0 {
		return ""
	}
	parts := make([]string, len(bs))
	for i, b := range bs {
		cs := make([]string, len(b.Constraints))
		for j, c := range b.Constraints {
			cs[j] = fmtTypeName(c)
		}
		parts[i] = b.Var + ": " + strings.Join(cs, " + ")
	}
	return " where " + strings.Join(parts, ", ")
}

func fmtTypeDecl(d *TypeDecl) string {
	var b strings.Builder
	if d.Pub {
		b.WriteString("pub ")
	}
	b.WriteString("type " + d.Name + fmtTypeParams(d.Params) + fmtWhere(d.Where) + " = ")
	switch body := d.Body.(type) {
	case *SumBody:
		parts := make([]string, len(body.Variants))
		for i, v := range body.Variants {
			parts[i] = v.Name
			if len(v.Fields) > 0 {
				parts[i] += "(" + fmtFields(v.Fields) + ")"
			}
		}
		b.WriteString(strings.Join(parts, " | "))
	case *RecordBody:
		b.WriteString("{ " + fmtFields(body.Fields) + " }")
	case *AliasBody:
		b.WriteString(fmtType(body.Type))
	}
	if len(d.Derives) > 0 {
		b.WriteString(" derive(" + strings.Join(d.Derives, ", ") + ")")
	}
	return b.String()
}

func fmtFields(fs []*Field) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = f.Name + ": " + fmtType(f.Type)
	}
	return strings.Join(parts, ", ")
}

func fmtTypeParams(ps []string) string {
	if len(ps) == 0 {
		return ""
	}
	return "<" + strings.Join(ps, ", ") + ">"
}

func fmtTypeName(tn TypeName) string {
	if tn.Module != "" {
		return tn.Module + "." + tn.Name
	}
	return tn.Name
}

func fmtType(t Type) string {
	switch t := t.(type) {
	case *NamedType:
		name := t.Name
		if t.Module != "" {
			name = t.Module + "." + t.Name
		}
		if len(t.Args) == 0 {
			return name
		}
		args := make([]string, len(t.Args))
		for i, a := range t.Args {
			args[i] = fmtType(a)
		}
		return name + "<" + strings.Join(args, ", ") + ">"
	case *VarType:
		return t.Name
	case *RefType:
		if t.Mut {
			return "&mut " + fmtType(t.Elem)
		}
		return "&" + fmtType(t.Elem)
	case *FnType:
		ps := make([]string, len(t.Params))
		for i, p := range t.Params {
			ps[i] = fmtType(p)
		}
		return "fn(" + strings.Join(ps, ", ") + ") -> " + fmtType(t.Result)
	case *TupleType:
		es := make([]string, len(t.Elems))
		for i, e := range t.Elems {
			es[i] = fmtType(e)
		}
		return "(" + strings.Join(es, ", ") + ")"
	default:
		return "?"
	}
}

func (f *formatter) blockStmts(b *Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		f.stmt(s)
	}
}

func (f *formatter) stmt(s Stmt) {
	switch s := s.(type) {
	case *LetStmt:
		mut := ""
		if s.Mut {
			mut = "mut "
		}
		ty := ""
		if s.Type != nil {
			ty = ": " + fmtType(s.Type)
		}
		f.line(fmt.Sprintf("let %s%s%s = %s", mut, fmtPattern(s.Pat), ty, fmtExpr(s.Init, 0)))
	case *UseStmt:
		ps := make([]string, len(s.Pats))
		for i, p := range s.Pats {
			ps[i] = fmtPattern(p)
		}
		f.line("use " + strings.Join(ps, ", ") + " <- " + fmtExpr(s.Call, 0))
	case *AssignStmt:
		f.line(fmtExpr(s.LValue, 0) + " " + s.Op.String() + " " + fmtExpr(s.Value, 0))
	case *ExprStmt:
		f.formatExprStmt(s.X)
	}
}

// formatExprStmt prints block-like expressions multi-line, others on one line.
func (f *formatter) formatExprStmt(x Expr) {
	switch x := x.(type) {
	case *MatchExpr:
		f.line("match " + fmtExpr(x.Scrutinee, 0) + " {")
		f.indent++
		for _, arm := range x.Arms {
			guard := ""
			if arm.Guard != nil {
				guard = " if " + fmtExpr(arm.Guard, 0)
			}
			f.line(fmtPattern(arm.Pat) + guard + " -> " + fmtExpr(arm.Body, 0))
		}
		f.indent--
		f.line("}")
	default:
		f.line(fmtExpr(x, 0))
	}
}
