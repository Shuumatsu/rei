package ast

import (
	"fmt"
	"strings"

	"rei.dev/shared/token"
)

// Expression and pattern formatting for `rei fmt`. fmtExpr parenthesizes a
// sub-expression only when the surrounding context binds tighter than it does,
// so the output round-trips through the parser.
//
// Precedence and associativity come from the shared operator-properties table
// (BinOpInfo/UnOpInfo, GRAMMAR.md §8) — the same table the Pratt parser consumes
// — so the printer reconstructs exactly the parentheses the parser requires.
// PrecPipe, PrecPrefix, PrecPostfix, and PrecAtom are reused from that table.
//
// Comments inside an expression (between record-literal fields, between list or
// argument elements, inside an inline block, or trailing an element) are
// preserved by the comment-aware path: when a pending comment falls within a
// comma/element-separated construct's span, that construct is printed multi-line
// with each comment anchored to the element it followed in the source, and the
// comment cursor (f.ci) is advanced as those comments are emitted. Constructs
// with no interior comment keep their original single-line form, so meaning- and
// idempotence-preservation are unchanged for comment-free code.

// commentBefore reports whether the next pending comment starts before pos.
func (f *formatter) commentBefore(pos token.Pos) bool {
	return f.ci < len(f.comments) && f.comments[f.ci].Pos.Offset < pos.Offset
}

// commentsIn reports whether any pending comment lies strictly inside [start,end)
// — i.e. within a construct's source span, which is what forces a multi-line,
// comment-anchored rendering of that construct.
func (f *formatter) commentsIn(start, end token.Pos) bool {
	return f.ci < len(f.comments) &&
		f.comments[f.ci].Pos.Offset >= start.Offset &&
		f.comments[f.ci].Pos.Offset < end.Offset
}

// takeLeadingComments returns, and consumes, the text of every pending comment
// that starts before pos (own-line comments preceding the element starting at
// pos), each as its own entry. Returns nil when there is none.
func (f *formatter) takeLeadingComments(pos token.Pos) []string {
	var parts []string
	for f.commentBefore(pos) {
		parts = append(parts, f.comments[f.ci].Text)
		f.ci++
	}
	return parts
}

// takeTrailingCommentBefore returns, and consumes, the pending comment(s) on
// source line `line` whose offset is in [from, next) — a trailing `// …` on the
// same line as an element's last content token, bounded by the following
// element's start so that when several elements share one source line the
// comment trails the element it actually follows. A comment on a later line is a
// leading comment of the next element and is left for it.
//
// `line` is the element's real content end line, computed from its formatted
// body — not from its AST span end, which can over-extend past a suppressed
// NEWLINE inside brackets (the parser's peek advances over such newlines, so a
// node's span End may land on the following line). Returns "" when none.
func (f *formatter) takeTrailingCommentBefore(from token.Pos, line int, next token.Pos) string {
	var parts []string
	for f.ci < len(f.comments) && f.comments[f.ci].Pos.Line == line &&
		f.comments[f.ci].Pos.Offset >= from.Offset &&
		f.comments[f.ci].Pos.Offset < next.Offset {
		parts = append(parts, f.comments[f.ci].Text)
		f.ci++
	}
	return strings.Join(parts, " ")
}

// fmtExpr formats e, wrapping it in parentheses when the context requires at
// least minPrec but e binds looser.
func (f *formatter) fmtExpr(e Expr, minPrec int) string {
	s, p := f.fmtExprPrec(e)
	if p < minPrec {
		return "(" + s + ")"
	}
	return s
}

func (f *formatter) fmtExprPrec(e Expr) (string, int) {
	switch e := e.(type) {
	case *Ident:
		return e.Name, PrecAtom
	case *Literal:
		return litSrc(e), PrecAtom
	case *Paren:
		// A Paren is purely syntactic grouping. Make it transparent and let the
		// inner expression's true precedence drive the parent's minPrec check, so
		// parentheses are reinserted exactly where precedence/associativity require.
		return f.fmtExprPrec(e.X)
	case *Ascription:
		return "(" + f.fmtExpr(e.X, 0) + " : " + fmtType(e.Type) + ")", PrecAtom
	case *Downcast:
		return "as<" + fmtType(e.Type) + ">(" + f.fmtExpr(e.X, 0) + ")", PrecAtom
	case *TupleLit:
		if len(e.Elems) == 1 {
			// A 1-tuple needs the trailing comma so it does not re-parse as grouping.
			return "(" + f.fmtExpr(e.Elems[0], 0) + ",)", PrecAtom
		}
		return f.bracketed("(", ")", e, e.Elems), PrecAtom
	case *SliceLit:
		_, end := e.Span()
		if e.HasTail || !f.commentsIn(spanStart(e), end) {
			s := "[" + f.joinExprs(e.Elems)
			if e.HasTail {
				if len(e.Elems) > 0 {
					s += ", "
				}
				s += ".." + f.fmtExpr(e.Tail, 0)
			}
			return s + "]", PrecAtom
		}
		return f.bracketed("[", "]", e, e.Elems), PrecAtom
	case *Unary:
		op := e.Op.String()
		if e.Op == token.AMP && e.Mut {
			op = "&mut "
		}
		p := PrecPrefix
		if info, ok := UnOpInfo(e.Op); ok {
			p = info.Prec
		}
		return op + f.fmtExpr(e.X, p), p
	case *Binary:
		// Drive precedence AND associativity from the shared table. For a
		// left-assoc op the left child may equal this precedence but the right
		// must bind tighter (so `a - b - c` re-parses as `(a-b)-c`); right-assoc
		// mirrors it; a non-assoc op (comparisons) prints BOTH children at p+1, so
		// a nested comparison self-parenthesizes — `(a<b)==(c<d)` stays grouped and
		// re-parses (comparisons do not chain, GRAMMAR.md §8 level 10).
		info, _ := BinOpInfo(e.Op)
		p := info.Prec
		lp, rp := p, p
		switch info.Assoc {
		case AssocLeft:
			rp = p + 1
		case AssocRight:
			lp = p + 1
		default: // AssocNone
			lp, rp = p+1, p+1
		}
		return f.fmtExpr(e.Left, lp) + " " + e.Op.String() + " " + f.fmtExpr(e.Right, rp), p
	case *Pipe:
		return f.fmtExpr(e.Left, PrecPipe) + " |> " + f.fmtExpr(e.Right, PrecPipe+1), PrecPipe
	case *Call:
		return f.fmtExpr(e.Fn, PrecPostfix) + f.argList(e, e.Args), PrecPostfix
	case *Index:
		return f.fmtExpr(e.Recv, PrecPostfix) + "[" + f.fmtExpr(e.Index, 0) + "]", PrecPostfix
	case *SliceExpr:
		var lo, hi string
		if e.Low != nil {
			lo = f.fmtExpr(e.Low, 0)
		}
		if e.High != nil {
			hi = f.fmtExpr(e.High, 0)
		}
		sep := ".."
		if e.Inclusive {
			sep = "..="
		}
		return f.fmtExpr(e.Recv, PrecPostfix) + "[" + lo + sep + hi + "]", PrecPostfix
	case *FieldAccess:
		op := "."
		if e.Path {
			op = "::"
		}
		return f.fmtExpr(e.Recv, PrecPostfix) + op + e.Name, PrecPostfix
	case *TupleField:
		return fmt.Sprintf("%s.%d", f.fmtExpr(e.Recv, PrecPostfix), e.Index), PrecPostfix
	case *MethodCall:
		op := "."
		if e.Path {
			op = "::"
		}
		return f.fmtExpr(e.Recv, PrecPostfix) + op + e.Name + f.argList(e, e.Args), PrecPostfix
	case *Closure:
		return f.fmtClosure(e), PrecAtom
	case *Constructor:
		s := conPathSrc(e.Con)
		if e.Fields != nil {
			s += f.fieldInitBlock(e)
		} else if e.HasParens {
			s += f.argList(e, e.Args)
		}
		return s, PrecPostfix
	case *RecordLit:
		return fmtTypeName(e.Type) + f.fieldInitBlock(e), PrecAtom
	case *RecordUpd:
		return f.recordUpd(e), PrecAtom
	case *MatchExpr:
		return f.matchValue(e), PrecAtom
	case *IfExpr:
		var b strings.Builder
		if e.LetExpr != nil {
			b.WriteString("if let " + fmtPattern(e.LetPat) + " = " + f.fmtExpr(e.LetExpr, 0))
		} else {
			b.WriteString("if " + f.fmtExpr(e.Cond, 0))
		}
		b.WriteString(" " + f.fmtBlockInline(e.Then))
		if e.Else != nil {
			b.WriteString(" else " + f.fmtExpr(e.Else, 0))
		}
		return b.String(), PrecAtom
	case *Block:
		return f.fmtBlockInline(e), PrecAtom
	case *UnsafeExpr:
		return "unsafe " + f.fmtBlockInline(e.Body), PrecAtom
	default:
		return "?", PrecAtom
	}
}

// indentAt returns depth levels of indentation, used to align the continuation
// lines of a multi-line expression body.
func (f *formatter) indentAt(depth int) string { return strings.Repeat(indentUnit, depth) }

// elem is one entry in a multi-line construct: its source start plus the
// already-formatted body text (without a trailing separator). The body is
// produced by the caller at the inner indent level so nested multi-line
// constructs align correctly.
type elem struct {
	start token.Pos
	body  string
	sep   string // separator suffix, e.g. "," (empty for none)
}

// contentEndLine is the source line of the element's last content token,
// computed from start plus the newline count of its (source-derived) body. This
// is more reliable than the AST span End, which can over-extend past a
// suppressed NEWLINE inside brackets.
func (e elem) contentEndLine() int { return e.start.Line + strings.Count(e.body, "\n") }

// emitMultiline renders a multi-line construct: opener (already containing its
// trailing newline), each item with its leading/own-line and trailing same-line
// comments anchored, any dangling comments before close, and the closer at the
// outer indent. items[i] bodies were built at inner = f.indent+1; the trailing
// comment of item i is bounded by item i+1's start (or end for the last) so a
// comment on a shared source line attaches to the element it actually follows.
func (f *formatter) emitMultiline(opener, closer string, items []elem, end token.Pos) string {
	inner := f.indent + 1
	var b strings.Builder
	b.WriteString(opener)
	for i, it := range items {
		for _, c := range f.takeLeadingComments(it.start) {
			b.WriteString(f.indentAt(inner) + c + "\n")
		}
		b.WriteString(f.indentAt(inner) + it.body + it.sep)
		next := end
		if i+1 < len(items) {
			next = items[i+1].start
		}
		if c := f.takeTrailingCommentBefore(it.start, it.contentEndLine(), next); c != "" {
			b.WriteString(" " + c)
		}
		b.WriteString("\n")
	}
	for _, c := range f.takeLeadingComments(end) {
		b.WriteString(f.indentAt(inner) + c + "\n")
	}
	b.WriteString(f.indentAt(f.indent) + closer)
	return b.String()
}

// atInner formats each element's body at the inner indent level (f.indent+1) so
// that a nested multi-line element's continuation lines line up under it.
func (f *formatter) atInner(build func()) {
	f.indent++
	build()
	f.indent--
}

func (f *formatter) exprElems(es []Expr) []elem {
	items := make([]elem, len(es))
	f.atInner(func() {
		for i, e := range es {
			items[i] = elem{start: spanStart(e), body: f.fmtExpr(e, 0), sep: ","}
		}
	})
	return items
}

func (f *formatter) fieldInitElems(fs []*FieldInit) []elem {
	items := make([]elem, len(fs))
	f.atInner(func() {
		for i, fi := range fs {
			items[i] = elem{start: spanStart(fi), body: f.fieldInitSrc(fi), sep: ","}
		}
	})
	return items
}

// bracketed renders a comma-separated bracketed construct (tuple/list) multi-line
// when it carries an interior comment, anchoring each comment to the element it
// followed. node provides the closing-bracket span so a comment that trails the
// final element (before the `]`/`)`) is still captured.
func (f *formatter) bracketed(open, close string, node Node, elems []Expr) string {
	_, end := node.Span()
	if !f.commentsIn(spanStart(node), end) {
		return open + f.joinExprs(elems) + close
	}
	return f.emitMultiline(open+"\n", close, f.exprElems(elems), end)
}

// argList renders a call/method-call/constructor argument list, multi-line when
// it carries an interior comment.
func (f *formatter) argList(node Node, args []Expr) string {
	_, end := node.Span()
	if !f.commentsIn(spanStart(node), end) || len(args) == 0 {
		return "(" + f.joinExprs(args) + ")"
	}
	return f.emitMultiline("(\n", ")", f.exprElems(args), end)
}

// fieldInitBlock renders the `{ … }` field list of a record literal or a
// record-form constructor, multi-line when it carries an interior comment.
func (f *formatter) fieldInitBlock(node Node) string {
	var fields []*FieldInit
	switch n := node.(type) {
	case *RecordLit:
		fields = n.Fields
	case *Constructor:
		fields = n.Fields
	}
	_, end := node.Span()
	if !f.commentsIn(spanStart(node), end) {
		return " { " + f.fmtFieldInits(fields) + " }"
	}
	return f.emitMultiline(" {\n", "}", f.fieldInitElems(fields), end)
}

// recordUpd renders `{ ..base, f: e, … }`. When it carries an interior comment it
// is printed multi-line, but `{ ..base,` stays on the opening line: a NEWLINE
// straight after `{` would make the parser read a block, not a record update
// (parseBraceExpr keys off `..` immediately following `{`).
func (f *formatter) recordUpd(e *RecordUpd) string {
	_, end := e.Span()
	if !f.commentsIn(spanStart(e), end) {
		return "{ .." + f.fmtExpr(e.Base, 0) + ", " + f.fmtFieldInits(e.Fields) + " }"
	}
	var base string
	f.atInner(func() { base = f.fmtExpr(e.Base, 0) })
	baseStart := spanStart(e.Base)
	baseLine := baseStart.Line + strings.Count(base, "\n")
	opener := "{ .." + base + ","
	// A trailing comment on the base, bounded by the first field's start.
	next := end
	if len(e.Fields) > 0 {
		next = spanStart(e.Fields[0])
	}
	if c := f.takeTrailingCommentBefore(baseStart, baseLine, next); c != "" {
		opener += " " + c
	}
	opener += "\n"
	return f.emitMultiline(opener, "}", f.fieldInitElems(e.Fields), end)
}

// matchValue renders a value-position `match e { … }`, multi-line when it carries
// an interior comment (a comment trailing an arm, or on its own line before one).
func (f *formatter) matchValue(e *MatchExpr) string {
	_, end := e.Span()
	if !f.commentsIn(spanStart(e), end) {
		var arms []string
		for _, a := range e.Arms {
			arms = append(arms, f.armSrc(a))
		}
		return "match " + f.fmtExpr(e.Scrutinee, 0) + " { " + strings.Join(arms, ", ") + " }"
	}
	scrut := f.fmtExpr(e.Scrutinee, 0)
	items := make([]elem, len(e.Arms))
	f.atInner(func() {
		for i, a := range e.Arms {
			items[i] = elem{start: spanStart(a), body: f.armSrc(a)}
		}
	})
	return f.emitMultiline("match "+scrut+" {\n", "}", items, end)
}

func (f *formatter) armSrc(a *MatchArm) string {
	g := ""
	if a.Guard != nil {
		g = " if " + f.fmtExpr(a.Guard, 0)
	}
	return fmtPattern(a.Pat) + g + " -> " + f.fmtExpr(a.Body, 0)
}

func (f *formatter) fmtClosure(c *Closure) string {
	var ps []string
	for _, p := range c.Params {
		s := fmtPattern(p.Pat)
		if p.Type != nil {
			s += ": " + fmtType(p.Type)
		}
		ps = append(ps, s)
	}
	head := "|" + strings.Join(ps, ", ") + "|"
	if c.Result != nil {
		return head + " -> " + fmtType(c.Result) + " " + f.fmtBlockInline(c.Body.(*Block))
	}
	return head + " " + f.fmtExpr(c.Body, 0)
}

// fmtBlockInline renders a block on one line, or multi-line when it carries an
// interior comment so the comment stays anchored to the statement it followed.
func (f *formatter) fmtBlockInline(b *Block) string {
	if b == nil || len(b.Stmts) == 0 {
		return "{}"
	}
	_, end := b.Span()
	if !f.commentsIn(spanStart(b), end) {
		parts := make([]string, len(b.Stmts))
		for i, s := range b.Stmts {
			parts[i] = f.stmtInline(s)
		}
		return "{ " + strings.Join(parts, "; ") + " }"
	}
	items := make([]elem, len(b.Stmts))
	f.atInner(func() {
		for i, s := range b.Stmts {
			items[i] = elem{start: spanStart(s), body: f.stmtInline(s)}
		}
	})
	return f.emitMultiline("{\n", "}", items, end)
}

func (f *formatter) stmtInline(s Stmt) string {
	switch s := s.(type) {
	case *LetStmt:
		mut := ""
		if s.Mut {
			mut = "mut "
		}
		return "let " + mut + fmtPattern(s.Pat) + " = " + f.fmtExpr(s.Init, 0)
	case *UseStmt:
		ps := make([]string, len(s.Pats))
		for i, p := range s.Pats {
			ps[i] = fmtPattern(p)
		}
		return "use " + strings.Join(ps, ", ") + " <- " + f.fmtExpr(s.Call, 0)
	case *AssignStmt:
		return f.fmtExpr(s.LValue, 0) + " " + s.Op.String() + " " + f.fmtExpr(s.Value, 0)
	case *ExprStmt:
		return f.fmtExpr(s.X, 0)
	default:
		return "?"
	}
}

func (f *formatter) joinExprs(es []Expr) string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = f.fmtExpr(e, 0)
	}
	return strings.Join(parts, ", ")
}

func (f *formatter) fmtFieldInits(fs []*FieldInit) string {
	parts := make([]string, len(fs))
	for i, fi := range fs {
		parts[i] = f.fieldInitSrc(fi)
	}
	return strings.Join(parts, ", ")
}

func (f *formatter) fieldInitSrc(fi *FieldInit) string {
	if fi.Value == nil {
		return fi.Name
	}
	return fi.Name + ": " + f.fmtExpr(fi.Value, 0)
}

// spanStart returns the start position of a node's span.
func spanStart(n Node) token.Pos {
	s, _ := n.Span()
	return s
}

// fmtFieldPats renders record/record-variant pattern fields: `name` (punning) or
// `name: pat`. Patterns carry no comment positions, so these stay comment-free
// free functions.
func fmtFieldPats(fps []*FieldPat) string {
	parts := make([]string, len(fps))
	for i, fp := range fps {
		if fp.Pat == nil {
			parts[i] = fp.Name
		} else {
			parts[i] = fp.Name + ": " + fmtPattern(fp.Pat)
		}
	}
	return strings.Join(parts, ", ")
}

func conPathSrc(c ConPath) string {
	switch {
	case c.Leading:
		return "." + c.Name
	case c.Type != nil:
		return fmtTypeName(*c.Type) + "::" + c.Name
	default:
		return c.Name
	}
}

func litSrc(l *Literal) string {
	switch l.Kind {
	case token.TRUE:
		return "true"
	case token.FALSE:
		return "false"
	default:
		return l.Lit
	}
}

func fmtPattern(p Pattern) string {
	switch p := p.(type) {
	case *WildcardPat:
		return "_"
	case *LitPat:
		return p.Lit
	case *BindPat:
		return p.Name
	case *ConPat:
		s := conPathSrc(p.Con)
		if p.Fields != nil {
			s += " { " + fmtFieldPats(p.Fields) + " }"
		} else if len(p.Args) > 0 {
			parts := make([]string, len(p.Args))
			for i, a := range p.Args {
				parts[i] = fmtPattern(a)
			}
			s += "(" + strings.Join(parts, ", ") + ")"
		}
		return s
	case *RecordPat:
		return "{ " + fmtFieldPats(p.Fields) + " }"
	case *TuplePat:
		parts := make([]string, len(p.Elems))
		for i, e := range p.Elems {
			parts[i] = fmtPattern(e)
		}
		if len(parts) == 1 {
			// A 1-tuple pattern needs the trailing comma so it does not re-parse as grouping.
			return "(" + parts[0] + ",)"
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case *SlicePat:
		parts := make([]string, 0, len(p.Elems)+1)
		for _, e := range p.Elems {
			parts = append(parts, fmtPattern(e))
		}
		if p.HasRest {
			parts = append(parts, ".."+p.Rest)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *OrPat:
		parts := make([]string, len(p.Alts))
		for i, a := range p.Alts {
			parts[i] = fmtPattern(a)
		}
		return strings.Join(parts, " | ")
	case *AsPat:
		return p.Name + " @ " + fmtPattern(p.Pat)
	default:
		return "?"
	}
}
