package ast

import (
	"fmt"
	"strings"

	"rei.dev/shared/token"
)

// Format pretty-prints a Module back to canonical rei source (the `rei fmt`
// command). Output is re-parseable: expressions are parenthesized only where
// precedence requires it. Four-space indentation; declarations separated by a
// blank line. Comments are dropped (use FormatWithComments to keep them).
func Format(m *Module) string { return FormatWithComments(m, nil) }

// FormatWithComments is Format that also restores comments, anchoring each to the
// construct it belongs to so none is dropped or moved to a different construct:
//
//   - At statement / declaration / match-arm granularity a comment on its own
//     line becomes a standalone line before the node it precedes, and a comment
//     on the same line as a node trails it.
//   - Inside an expression or a normally single-line construct — a record
//     literal or record-update field list, a positional/record constructor
//     payload, a sum-type variant list, a record-type field list, a tuple/list
//     literal, a call/method argument list, an inline block expression, or a
//     value-position match — a construct that carries an interior comment is
//     printed multi-line with each comment kept on (or just before) the element
//     it annotated in the source. A construct with no interior comment keeps its
//     single-line form, so comment-free programs format exactly as before.
//
// Comments attached to a type-argument or `where`-clause position (e.g. inside
// `List<Int>` or `where k: Comparable`) are the one remaining gap: those format
// on one line and carry no comment anchor, so such a comment is emitted at the
// nearest enclosing statement/decl boundary rather than inline. This never drops
// or reorders a comment across constructs; it only widens its anchor.
func FormatWithComments(m *Module, comments []token.Comment) string {
	f := &formatter{comments: comments}
	for _, im := range m.Imports {
		start, end := im.Span()
		f.leading(start)
		f.line(fmtImport(im))
		f.emitted(end)
	}
	if len(m.Imports) > 0 && len(m.Decls) > 0 {
		f.nl()
	}
	for i, d := range m.Decls {
		start, end := d.Span()
		if i > 0 {
			f.nl()
		}
		f.leading(start)
		f.decl(d)
		f.emitted(end)
	}
	f.leading(token.Pos{Offset: 1 << 62}) // dangling comments after the last decl
	return f.out()
}

type formatter struct {
	lines    []string
	indent   int
	comments []token.Comment
	ci       int // cursor into comments not yet emitted
	lastLine int // source line of the last emitted node, for trailing comments
}

// indentUnit is the formatter's per-level indentation (GRAMMAR.md examples use 4).
const indentUnit = "    "

// line appends s at the current indent. When s is a multi-line string produced
// by the comment-aware expression formatter, only the first physical line is
// re-indented; the continuation lines already carry their own absolute
// indentation (computed relative to f.indent when they were built), and each is
// pushed as its own slice element so leading/emitted comment placement and
// trailing-comment attachment operate per physical line.
func (f *formatter) line(s string) {
	prefix := strings.Repeat(indentUnit, f.indent)
	if !strings.Contains(s, "\n") {
		f.lines = append(f.lines, prefix+s)
		return
	}
	parts := strings.Split(s, "\n")
	f.lines = append(f.lines, prefix+parts[0])
	f.lines = append(f.lines, parts[1:]...)
}
func (f *formatter) nl() { f.lines = append(f.lines, "") }

func (f *formatter) out() string {
	if len(f.lines) == 0 {
		return ""
	}
	return strings.Join(f.lines, "\n") + "\n"
}

// leading emits, as their own lines at the current indent, every pending comment
// that starts before pos.
func (f *formatter) leading(pos token.Pos) {
	for f.ci < len(f.comments) && f.comments[f.ci].Pos.Offset < pos.Offset {
		f.line(f.comments[f.ci].Text)
		f.ci++
	}
}

// emitted records that a node ending at end was just written, and attaches any
// comments on that same line as a trailing comment on the last emitted line.
func (f *formatter) emitted(end token.Pos) {
	f.lastLine = end.Line
	for f.ci < len(f.comments) && f.comments[f.ci].Pos.Line == end.Line {
		if len(f.lines) > 0 {
			f.lines[len(f.lines)-1] += " " + f.comments[f.ci].Text
		} else {
			f.line(f.comments[f.ci].Text)
		}
		f.ci++
	}
}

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
		f.typeDecl(d)
	case *UsingDecl:
		pub := ""
		if d.Pub {
			pub = "pub "
		}
		if d.Value != nil {
			f.line(fmt.Sprintf("%susing %s = %s", pub, d.Name, f.fmtExpr(d.Value, 0)))
		} else {
			f.line(fmt.Sprintf("%susing %s%s = %s", pub, d.Name, fmtTypeParams(d.Params), fmtType(d.Type)))
		}
	case *InterfaceDecl:
		f.line("interface " + d.Name + fmtTypeParams(d.Params) + fmtEmbeds(d.Embeds) + " {")
		f.indent++
		for _, ms := range d.Methods {
			f.line(fmt.Sprintf("fn %s(%s)%s -> %s", ms.Name, fmtReceiver(ms.Recv, ms.Params), "", fmtType(ms.Result)))
		}
		f.indent--
		f.line("}")
	case *ImplDecl:
		f.line("impl " + fmtTypeName(*d.Type) + " {")
		f.indent++
		for i, m := range d.Methods {
			if i > 0 {
				f.nl()
			}
			pub := ""
			if m.Pub {
				pub = "pub "
			}
			f.line(fmt.Sprintf("%sfn %s(%s) -> %s {", pub, m.Name, fmtReceiver(m.Recv, m.Params), fmtType(m.Result)))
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
			cs[j] = fmtType(c)
		}
		parts[i] = b.Var + ": " + strings.Join(cs, " + ")
	}
	return " where " + strings.Join(parts, ", ")
}

// typeDecl emits a `type` declaration. A sum body that carries an interior
// comment (between variants, or trailing one) is printed in the OCaml-style
// multi-line form with a leading `|` on each variant, so the comment stays
// anchored to its variant and the output re-parses (parseSumBody accepts the
// leading-pipe, newline-continued form).
func (f *formatter) typeDecl(d *TypeDecl) {
	head := ""
	if d.Pub {
		head = "pub "
	}
	head += "type " + d.Name + fmtTypeParams(d.Params) + fmtWhere(d.Where) + " = "
	derive := ""
	if len(d.Derives) > 0 {
		derive = " derive(" + strings.Join(d.Derives, ", ") + ")"
	}
	switch body := d.Body.(type) {
	case *SumBody:
		if _, end := body.Span(); f.commentsIn(spanStart(body), end) {
			f.sumDeclMultiline(head, body, derive)
			return
		}
	case *RecordBody:
		if _, end := body.Span(); f.commentsIn(spanStart(body), end) {
			f.recordDeclMultiline(head, body, derive)
			return
		}
	}
	var b strings.Builder
	b.WriteString(head)
	switch body := d.Body.(type) {
	case *SumBody:
		parts := make([]string, len(body.Variants))
		for i, v := range body.Variants {
			parts[i] = fmtVariant(v)
		}
		b.WriteString(strings.Join(parts, " | "))
	case *RecordBody:
		b.WriteString("{ " + fmtFields(body.Fields) + " }")
	case *AliasBody:
		b.WriteString(fmtType(body.Type))
	}
	b.WriteString(derive)
	f.line(b.String())
}

// sumDeclMultiline prints `type N =` then one `    | Variant` per line, anchoring
// each interior comment to the variant it followed.
func (f *formatter) sumDeclMultiline(head string, body *SumBody, derive string) {
	f.line(strings.TrimRight(head, " ")) // `type N =` (trailing space trimmed)
	f.indent++
	_, end := body.Span()
	for i, v := range body.Variants {
		vStart := spanStart(v)
		for _, c := range f.takeLeadingComments(vStart) {
			f.line(c)
		}
		variant := fmtVariant(v)
		line := "| " + variant
		// derive must stay on the last variant's line (a newline before `derive`
		// would not re-parse at top level), and before any trailing comment so the
		// comment does not swallow it.
		if i == len(body.Variants)-1 {
			line += derive
		}
		f.line(line)
		next := end
		if i+1 < len(body.Variants) {
			next = spanStart(body.Variants[i+1])
		}
		// A variant is rendered single-line, so its trailing comment is on the
		// variant's own start line.
		vLine := vStart.Line + strings.Count(variant, "\n")
		if c := f.takeTrailingCommentBefore(vStart, vLine, next); c != "" {
			f.lines[len(f.lines)-1] += " " + c
		}
	}
	for _, c := range f.takeLeadingComments(end) {
		f.line(c)
	}
	f.indent--
}

// recordDeclMultiline prints `type N = {` then one `    field: T,` per line,
// anchoring each interior comment to the field it followed. parseRecordBody
// suppresses newlines inside `{ … }`, so the multi-line form re-parses.
func (f *formatter) recordDeclMultiline(head string, body *RecordBody, derive string) {
	f.line(head + "{")
	f.indent++
	_, end := body.Span()
	for i, fld := range body.Fields {
		fStart := spanStart(fld)
		for _, c := range f.takeLeadingComments(fStart) {
			f.line(c)
		}
		text := fld.Name + ": " + fmtType(fld.Type)
		f.line(text + ",")
		next := end
		if i+1 < len(body.Fields) {
			next = spanStart(body.Fields[i+1])
		}
		fLine := fStart.Line + strings.Count(text, "\n")
		if c := f.takeTrailingCommentBefore(fStart, fLine, next); c != "" {
			f.lines[len(f.lines)-1] += " " + c
		}
	}
	for _, c := range f.takeLeadingComments(end) {
		f.line(c)
	}
	f.indent--
	// derive must follow the closing brace on the same line to re-parse.
	f.line("}" + derive)
}

func fmtFields(fs []*Field) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = f.Name + ": " + fmtType(f.Type)
	}
	return strings.Join(parts, ", ")
}

// fmtVariant renders an ADT variant: nullary `C`, positional `C(T, …)` (types
// only), or record `C { f: T, … }`.
func fmtVariant(v *Variant) string {
	if len(v.Fields) == 0 {
		return v.Name
	}
	if v.IsRecord {
		return v.Name + " { " + fmtFields(v.Fields) + " }"
	}
	parts := make([]string, len(v.Fields))
	for i, f := range v.Fields {
		parts[i] = fmtType(f.Type)
	}
	return v.Name + "(" + strings.Join(parts, ", ") + ")"
}

func fmtTypeParams(ps []string) string {
	if len(ps) == 0 {
		return ""
	}
	return "<" + strings.Join(ps, ", ") + ">"
}

// fmtEmbeds renders an interface's `: A + B` embed list, or "" for none.
func fmtEmbeds(es []Type) string {
	if len(es) == 0 {
		return ""
	}
	ss := make([]string, len(es))
	for i, e := range es {
		ss[i] = fmtType(e)
	}
	return ": " + strings.Join(ss, " + ")
}

func fmtTypeName(tn TypeName) string {
	if tn.Module != "" {
		return tn.Module + "::" + tn.Name
	}
	return tn.Name
}

func fmtType(t Type) string {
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
		if len(es) == 1 {
			// A 1-tuple type needs the trailing comma so it does not re-parse as grouping.
			return "(" + es[0] + ",)"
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
		start, end := s.Span()
		f.leading(start)
		f.stmt(s)
		f.emitted(end)
	}
	_, bend := b.Span()
	f.leading(bend) // comments after the last statement, before the closing `}`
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
		f.line(fmt.Sprintf("let %s%s%s = %s", mut, fmtPattern(s.Pat), ty, f.fmtExpr(s.Init, 0)))
	case *UseStmt:
		ps := make([]string, len(s.Pats))
		for i, p := range s.Pats {
			ps[i] = fmtPattern(p)
		}
		f.line("use " + strings.Join(ps, ", ") + " <- " + f.fmtExpr(s.Call, 0))
	case *AssignStmt:
		f.line(f.fmtExpr(s.LValue, 0) + " " + s.Op.String() + " " + f.fmtExpr(s.Value, 0))
	case *ExprStmt:
		f.formatExprStmt(s.X)
	}
}

// formatExprStmt prints block-like expressions multi-line, others on one line.
func (f *formatter) formatExprStmt(x Expr) {
	switch x := x.(type) {
	case *MatchExpr:
		f.line("match " + f.fmtExpr(x.Scrutinee, 0) + " {")
		f.indent++
		for _, arm := range x.Arms {
			astart, aend := arm.Span()
			f.leading(astart)
			guard := ""
			if arm.Guard != nil {
				guard = " if " + f.fmtExpr(arm.Guard, 0)
			}
			f.line(fmtPattern(arm.Pat) + guard + " -> " + f.fmtExpr(arm.Body, 0))
			f.emitted(aend)
		}
		f.indent--
		f.line("}")
	default:
		f.line(f.fmtExpr(x, 0))
	}
}
