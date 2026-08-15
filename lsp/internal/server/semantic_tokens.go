package server

import (
	"context"
	"sort"
	"strings"

	"go.lsp.dev/protocol"

	"rei.dev/compiler/syntax/token"
	"rei.dev/compiler/typing/typecheck"
	"rei.dev/ir/span"
	"rei.dev/ir/surface"
	"rei.dev/lsp/internal/workspace"
)

// Semantic-token highlighting reuses the compiler front end as the single source
// of truth — no separate grammar. Three layers refine each other, ordered by how
// reliably they are available so coloring degrades gracefully while typing:
//
//  1. Lexer  (always): keyword/string/number/operator + comment trivia, with a
//     baseline of variable for a lowercase ident and type for an uppercase one.
//  2. AST    (when the parser recovered a Module): declaration & structural roles
//     — fn/method/type/interface/type-parameter names, params, fields, modules.
//  3. Sema   (when the file type-checks): use-site classification the AST can't
//     disambiguate (function vs variable, constructor ownership), built-in/prelude
//     defaultLibrary, and readonly for immutable bindings.
//
// The lexer token stream is the spine: layers 2–3 only upgrade a token's
// type/modifiers by byte offset; they never add or move tokens.

// semanticTokenTypes is the legend advertised in initialize; each name's index is
// its wire token-type value. Keep in lockstep with the st* constants.
var semanticTokenTypes = []string{
	"namespace",     // stNamespace
	"type",          // stType
	"interface",     // stInterface
	"typeParameter", // stTypeParameter
	"parameter",     // stParameter
	"variable",      // stVariable
	"property",      // stProperty
	"enumMember",    // stEnumMember
	"function",      // stFunction
	"method",        // stMethod
	"keyword",       // stKeyword
	"comment",       // stComment
	"string",        // stString
	"number",        // stNumber
	"operator",      // stOperator
}

const (
	stNamespace uint32 = iota
	stType
	stInterface
	stTypeParameter
	stParameter
	stVariable
	stProperty
	stEnumMember
	stFunction
	stMethod
	stKeyword
	stComment
	stString
	stNumber
	stOperator
)

// semanticTokenModifiers is the modifier legend; each name's index is its bit.
var semanticTokenModifiers = []string{
	"declaration",    // modDeclaration
	"readonly",       // modReadonly
	"defaultLibrary", // modDefaultLibrary
}

const (
	modDeclaration uint32 = 1 << iota
	modReadonly
	modDefaultLibrary
)

type tokenRole struct {
	typ  uint32
	mods uint32
}

type absToken struct {
	line, char, length uint32
	typ, mods          uint32
}

type stBuilder struct {
	text     string
	toks     []token.Token
	comments []token.Comment
	info     *typecheck.Info // nil when the file did not type-check

	// byName indexes IDENT/UIDENT token offsets by their literal (each list is
	// ascending), so a role can be bound to the right name occurrence.
	byName       map[string][]int
	roleByOffset map[int]tokenRole
}

func (s *Server) semanticTokens(ctx context.Context, doc *workspace.Document) (*protocol.SemanticTokens, error) {
	// A superseded semanticTokens request (the buffer changed again before we ran)
	// should not waste work building a stale stream; bail before the AST walk.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := &stBuilder{
		text:         doc.Text,
		toks:         doc.Tokens,
		comments:     doc.Comments,
		info:         doc.Info,
		byName:       map[string][]int{},
		roleByOffset: map[int]tokenRole{},
	}
	for _, t := range b.toks {
		if t.Kind == token.IDENT || t.Kind == token.UIDENT {
			b.byName[t.Lit] = append(b.byName[t.Lit], t.Pos.Offset)
		}
	}
	// Layers 2/3 run only over a recovered AST. A malformed partial tree must
	// never crash highlighting, so a walk panic falls back to the lexer baseline.
	if doc.Module != nil {
		func() {
			defer func() { _ = recover() }()
			for _, d := range doc.Module.Decls {
				b.walkDecl(d)
			}
		}()
	}
	return &protocol.SemanticTokens{Data: b.encode()}, nil
}

// encode applies the lexer baseline, overlays the AST/sema roles, splits any
// multi-line token, sorts, and delta-encodes the LSP 5-tuple stream.
func (b *stBuilder) encode() []uint32 {
	var out []absToken
	for _, t := range b.toks {
		typ, ok := baselineType(t.Kind)
		if !ok {
			continue
		}
		mods := uint32(0)
		if r, found := b.roleByOffset[t.Pos.Offset]; found {
			typ, mods = r.typ, r.mods
		}
		b.emit(&out, t.Pos, b.slice(t.Pos.Offset, t.End.Offset), typ, mods)
	}
	for _, c := range b.comments {
		b.emit(&out, c.Pos, c.Text, stComment, 0)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].char < out[j].char
	})
	data := make([]uint32, 0, len(out)*5)
	var prevLine, prevChar uint32
	for _, t := range out {
		dl := t.line - prevLine
		dc := t.char
		if dl == 0 {
			dc = t.char - prevChar
		}
		data = append(data, dl, dc, t.length, t.typ, t.mods)
		prevLine, prevChar = t.line, t.char
	}
	return data
}

// emit appends one absToken per source line the raw text covers (LSP forbids a
// token spanning lines, so multi-line block comments and raw strings are split).
func (b *stBuilder) emit(out *[]absToken, start span.Pos, raw string, typ, mods uint32) {
	if raw == "" {
		return
	}
	line := uint32(start.Line - 1)
	col := utf16Col(b.text, start)
	segStart := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' {
			if seg := strings.TrimSuffix(raw[segStart:i], "\r"); utf16Len(seg) > 0 {
				*out = append(*out, absToken{line, col, utf16Len(seg), typ, mods})
			}
			line++
			col = 0
			segStart = i + 1
		}
	}
	// The final segment (a single-line token, or the last line of a multi-line
	// one) may still carry a trailing CR on CRLF input — strip it too.
	if seg := strings.TrimSuffix(raw[segStart:], "\r"); utf16Len(seg) > 0 {
		*out = append(*out, absToken{line, col, utf16Len(seg), typ, mods})
	}
}

func (b *stBuilder) slice(start, end int) string {
	if start < 0 || end > len(b.text) || start > end {
		return ""
	}
	return b.text[start:end]
}

// baselineType maps a lexer token kind to its layer-1 token type. It returns
// false for trivia that should not emit a token (NEWLINE/EOF/ILLEGAL).
func baselineType(k token.Kind) (uint32, bool) {
	switch {
	case k == token.NEWLINE || k == token.EOF || k == token.ILLEGAL:
		return 0, false
	case k == token.STRING || k == token.BYTE:
		return stString, true
	case k == token.INT || k == token.FLOAT:
		return stNumber, true
	case k == token.IDENT:
		return stVariable, true
	case k == token.UIDENT:
		return stType, true
	case k.IsKeyword() || k.IsReserved():
		return stKeyword, true
	default: // punctuation and operators
		return stOperator, true
	}
}

// firstAtOrAfter returns the offset of the first IDENT/UIDENT named name at or
// after byte offset from, or -1.
func (b *stBuilder) firstAtOrAfter(name string, from int) int {
	offs := b.byName[name]
	if i := sort.SearchInts(offs, from); i < len(offs) {
		return offs[i]
	}
	return -1
}

// setRole colors the first name token at/after from. Used where the AST records
// a bare Name but not its own span (declarations, qualified paths, member names).
func (b *stBuilder) setRole(name string, from int, typ, mods uint32) {
	if name == "" {
		return
	}
	if off := b.firstAtOrAfter(name, from); off >= 0 {
		b.roleByOffset[off] = tokenRole{typ, mods}
	}
}

// setRoleAt colors the token at exactly off — used where a node's span start is
// the name itself (Ident, VarType, BindPat, Param, Field, …).
func (b *stBuilder) setRoleAt(off int, typ, mods uint32) {
	b.roleByOffset[off] = tokenRole{typ, mods}
}

func startOf(n surface.Node) int { s, _ := n.Span(); return s.Offset }
func endOf(n surface.Node) int   { _, e := n.Span(); return e.Offset }

// isModuleName reports whether name denotes an importable module (prelude, an
// imported rei module, or a Go FFI package) rather than a value receiver.
func (b *stBuilder) isModuleName(name string) bool {
	if typecheck.IsPreludeModule(name) {
		return true
	}
	if b.info == nil {
		return false
	}
	return b.info.ReiModules[name] != nil || b.info.FFI[name] != nil
}

// ---------------------------------------------------------------------------
// AST walk (layer 2, with inline sema refinement for layer 3)
// ---------------------------------------------------------------------------

func (b *stBuilder) walkDecl(d surface.Decl) {
	switch d := d.(type) {
	case *surface.FnDecl:
		if d == nil {
			return
		}
		b.setRole(d.Name, startOf(d), stFunction, modDeclaration)
		for _, p := range d.Params {
			b.walkParam(p)
		}
		for _, w := range d.Where {
			b.walkBound(w)
		}
		b.walkType(d.Result)
		b.walkBlock(d.Body)
	case *surface.TypeDecl:
		if d == nil {
			return
		}
		b.setRole(d.Name, startOf(d), stType, modDeclaration)
		for _, p := range d.Params {
			b.setRole(p, startOf(d), stTypeParameter, 0)
		}
		for _, w := range d.Where {
			b.walkBound(w)
		}
		b.walkTypeBody(d.Body)
	case *surface.UsingDecl:
		if d == nil {
			return
		}
		b.setRole(d.Name, startOf(d), stType, modDeclaration)
		for _, p := range d.Params {
			b.setRole(p, startOf(d), stTypeParameter, 0)
		}
		b.walkType(d.Type)
	case *surface.InterfaceDecl:
		if d == nil {
			return
		}
		b.setRole(d.Name, startOf(d), stInterface, modDeclaration)
		for _, p := range d.Params {
			b.setRole(p, startOf(d), stTypeParameter, 0)
		}
		for _, e := range d.Embeds {
			b.walkType(e)
		}
		for _, m := range d.Methods {
			b.walkMethodSig(m)
		}
	case *surface.ImplDecl:
		if d == nil {
			return
		}
		b.walkTypeName(d.Type)
		for _, m := range d.Methods {
			b.walkMethod(m)
		}
	}
}

func (b *stBuilder) walkParam(p *surface.Param) {
	if p == nil {
		return
	}
	b.setRoleAt(startOf(p), stParameter, modDeclaration)
	b.walkType(p.Type)
}

func (b *stBuilder) walkBound(bd *surface.Bound) {
	if bd == nil {
		return
	}
	b.setRole(bd.Var, startOf(bd), stTypeParameter, 0)
	for _, c := range bd.Constraints {
		b.walkType(c)
	}
}

func (b *stBuilder) walkMethodSig(m *surface.MethodSig) {
	if m == nil {
		return
	}
	b.setRole(m.Name, startOf(m), stMethod, modDeclaration)
	for _, p := range m.Params {
		b.walkParam(p)
	}
	b.walkType(m.Result)
}

func (b *stBuilder) walkMethod(m *surface.Method) {
	if m == nil {
		return
	}
	b.setRole(m.Name, startOf(m), stMethod, modDeclaration)
	for _, p := range m.Params {
		b.walkParam(p)
	}
	b.walkType(m.Result)
	b.walkBlock(m.Body)
}

func (b *stBuilder) walkTypeBody(tb surface.TypeBody) {
	switch tb := tb.(type) {
	case *surface.SumBody:
		if tb == nil {
			return
		}
		for _, v := range tb.Variants {
			b.walkVariant(v)
		}
	case *surface.RecordBody:
		if tb == nil {
			return
		}
		for _, f := range tb.Fields {
			b.walkField(f)
		}
	case *surface.AliasBody:
		if tb == nil {
			return
		}
		b.walkType(tb.Type)
	}
}

func (b *stBuilder) walkVariant(v *surface.Variant) {
	if v == nil {
		return
	}
	b.setRole(v.Name, startOf(v), stEnumMember, modDeclaration)
	for _, f := range v.Fields {
		b.walkField(f)
	}
}

func (b *stBuilder) walkField(f *surface.Field) {
	if f == nil {
		return
	}
	if f.Name != "" { // positional variant fields have no name (span starts at the type)
		b.setRoleAt(startOf(f), stProperty, modDeclaration)
	}
	b.walkType(f.Type)
}

func (b *stBuilder) walkType(t surface.Type) {
	switch t := t.(type) {
	case *surface.NamedType:
		if t == nil {
			return
		}
		from := startOf(t)
		if t.Module != "" {
			b.setRole(t.Module, from, stNamespace, 0)
			if off := b.firstAtOrAfter(t.Module, from); off >= 0 {
				from = off + len(t.Module)
			}
		}
		b.setRole(t.Name, from, stType, 0)
		for _, a := range t.Args {
			b.walkType(a)
		}
	case *surface.VarType:
		if t == nil {
			return
		}
		b.setRoleAt(startOf(t), stTypeParameter, 0)
	case *surface.RefType:
		if t == nil {
			return
		}
		b.walkType(t.Elem)
	case *surface.FnType:
		if t == nil {
			return
		}
		for _, p := range t.Params {
			b.walkType(p)
		}
		b.walkType(t.Result)
	case *surface.TupleType:
		if t == nil {
			return
		}
		for _, e := range t.Elems {
			b.walkType(e)
		}
	}
}

func (b *stBuilder) walkTypeName(tn *surface.TypeName) {
	if tn == nil {
		return
	}
	from := startOf(tn)
	if tn.Module != "" {
		b.setRole(tn.Module, from, stNamespace, 0)
		if off := b.firstAtOrAfter(tn.Module, from); off >= 0 {
			from = off + len(tn.Module)
		}
	}
	b.setRole(tn.Name, from, stType, 0)
}

func (b *stBuilder) walkBlock(blk *surface.Block) {
	if blk == nil {
		return
	}
	for _, s := range blk.Stmts {
		b.walkStmt(s)
	}
}

func (b *stBuilder) walkStmt(s surface.Stmt) {
	switch s := s.(type) {
	case *surface.LetStmt:
		if s == nil {
			return
		}
		b.walkBindingPattern(s.Pat, s.Mut)
		b.walkType(s.Type)
		b.walkExpr(s.Init)
	case *surface.UseStmt:
		if s == nil {
			return
		}
		for _, p := range s.Pats {
			b.walkBindingPattern(p, false)
		}
		b.walkExpr(s.Call)
	case *surface.AssignStmt:
		if s == nil {
			return
		}
		b.walkExpr(s.LValue)
		b.walkExpr(s.Value)
	case *surface.ExprStmt:
		if s == nil {
			return
		}
		b.walkExpr(s.X)
	case *surface.Block:
		b.walkBlock(s)
	}
}

// walkBindingPattern handles the pattern of a `let`/`use`: a top-level binder is
// a variable declaration, readonly unless it was `let mut` (mutability does not
// propagate through a destructuring bind — TYPING.md §10).
func (b *stBuilder) walkBindingPattern(p surface.Pattern, mut bool) {
	if bp, ok := p.(*surface.BindPat); ok && bp != nil {
		mods := uint32(modDeclaration)
		if !mut {
			mods |= modReadonly
		}
		b.setRoleAt(startOf(bp), stVariable, mods)
		return
	}
	b.walkPattern(p)
}

func (b *stBuilder) walkPattern(p surface.Pattern) {
	switch p := p.(type) {
	case *surface.BindPat:
		if p == nil {
			return
		}
		b.setRoleAt(startOf(p), stVariable, modDeclaration)
	case *surface.ConPat:
		if p == nil {
			return
		}
		b.walkConPath(p.Con)
		for _, a := range p.Args {
			b.walkPattern(a)
		}
		for _, f := range p.Fields {
			b.walkFieldPat(f)
		}
	case *surface.RecordPat:
		if p == nil {
			return
		}
		for _, f := range p.Fields {
			b.walkFieldPat(f)
		}
	case *surface.TuplePat:
		if p == nil {
			return
		}
		for _, e := range p.Elems {
			b.walkPattern(e)
		}
	case *surface.SlicePat:
		if p == nil {
			return
		}
		for _, e := range p.Elems {
			b.walkPattern(e)
		}
		if p.HasRest && p.Rest != "" {
			b.setRole(p.Rest, startOf(p), stVariable, modDeclaration)
		}
	case *surface.OrPat:
		if p == nil {
			return
		}
		for _, a := range p.Alts {
			b.walkPattern(a)
		}
	case *surface.AsPat:
		if p == nil {
			return
		}
		b.setRoleAt(startOf(p), stVariable, modDeclaration)
		b.walkPattern(p.Pat)
	}
}

func (b *stBuilder) walkFieldPat(f *surface.FieldPat) {
	if f == nil {
		return
	}
	b.setRoleAt(startOf(f), stProperty, 0)
	b.walkPattern(f.Pat)
}

// walkConPath colors a constructor path `T.C` / `.C` / `C`: the optional owner
// type (and its module) and the variant name. Bare prelude constructors
// (Some/None/Ok/Err) carry the defaultLibrary modifier.
func (b *stBuilder) walkConPath(cp surface.ConPath) {
	start, _ := cp.Span()
	nameFrom := start.Offset
	if cp.Type != nil {
		tnFrom := start.Offset
		if cp.Type.Module != "" {
			b.setRole(cp.Type.Module, tnFrom, stNamespace, 0)
			if off := b.firstAtOrAfter(cp.Type.Module, tnFrom); off >= 0 {
				tnFrom = off + len(cp.Type.Module)
			}
		}
		b.setRole(cp.Type.Name, tnFrom, stType, 0)
		if off := b.firstAtOrAfter(cp.Type.Name, tnFrom); off >= 0 {
			nameFrom = off + len(cp.Type.Name)
		}
	}
	mods := uint32(0)
	if typecheck.IsPreludeConstructor(cp.Name) {
		mods |= modDefaultLibrary
	}
	b.setRole(cp.Name, nameFrom, stEnumMember, mods)
}

func (b *stBuilder) walkExpr(e surface.Expr) {
	switch e := e.(type) {
	case *surface.Ident:
		if e == nil {
			return
		}
		b.classifyIdent(e)
	case *surface.Paren:
		if e == nil {
			return
		}
		b.walkExpr(e.X)
	case *surface.Ascription:
		if e == nil {
			return
		}
		b.walkExpr(e.X)
		b.walkType(e.Type)
	case *surface.Downcast:
		if e == nil {
			return
		}
		b.walkType(e.Type)
		b.walkExpr(e.X)
	case *surface.TupleLit:
		if e == nil {
			return
		}
		for _, x := range e.Elems {
			b.walkExpr(x)
		}
	case *surface.SliceLit:
		if e == nil {
			return
		}
		for _, x := range e.Elems {
			b.walkExpr(x)
		}
		b.walkExpr(e.Tail)
	case *surface.Unary:
		if e == nil {
			return
		}
		b.walkExpr(e.X)
	case *surface.Binary:
		if e == nil {
			return
		}
		b.walkExpr(e.Left)
		b.walkExpr(e.Right)
	case *surface.Pipe:
		if e == nil {
			return
		}
		b.walkExpr(e.Left)
		b.walkExpr(e.Right)
	case *surface.Call:
		if e == nil {
			return
		}
		b.walkExpr(e.Fn)
		for _, a := range e.Args {
			b.walkExpr(a)
		}
	case *surface.Index:
		if e == nil {
			return
		}
		b.walkExpr(e.Recv)
		b.walkExpr(e.Index)
	case *surface.SliceExpr:
		if e == nil {
			return
		}
		b.walkExpr(e.Recv)
		if e.Low != nil {
			b.walkExpr(e.Low)
		}
		if e.High != nil {
			b.walkExpr(e.High)
		}
	case *surface.FieldAccess:
		if e == nil {
			return
		}
		b.walkExpr(e.Recv)
		if e.Recv != nil {
			if id, ok := e.Recv.(*surface.Ident); ok && b.isModuleName(id.Name) {
				b.markModule(id)
			}
			b.setRole(e.Name, endOf(e.Recv), stProperty, 0)
		}
	case *surface.TupleField:
		if e == nil {
			return
		}
		b.walkExpr(e.Recv)
	case *surface.MethodCall:
		if e == nil {
			return
		}
		b.walkExpr(e.Recv)
		if e.Recv != nil {
			typ := stMethod
			if id, ok := e.Recv.(*surface.Ident); ok && b.isModuleName(id.Name) {
				b.markModule(id)
				typ = stFunction // a module function, not a method
			}
			b.setRole(e.Name, endOf(e.Recv), typ, 0)
		}
		for _, a := range e.Args {
			b.walkExpr(a)
		}
	case *surface.Constructor:
		if e == nil {
			return
		}
		b.walkConPath(e.Con)
		for _, a := range e.Args {
			b.walkExpr(a)
		}
		for _, f := range e.Fields {
			b.walkFieldInit(f)
		}
	case *surface.RecordLit:
		if e == nil {
			return
		}
		b.walkTypeName(&e.Type)
		for _, f := range e.Fields {
			b.walkFieldInit(f)
		}
	case *surface.RecordUpd:
		if e == nil {
			return
		}
		b.walkExpr(e.Base)
		for _, f := range e.Fields {
			b.walkFieldInit(f)
		}
	case *surface.Closure:
		if e == nil {
			return
		}
		for _, p := range e.Params {
			b.walkClosureParam(p)
		}
		b.walkType(e.Result)
		b.walkExpr(e.Body)
	case *surface.MatchExpr:
		if e == nil {
			return
		}
		b.walkExpr(e.Scrutinee)
		for _, arm := range e.Arms {
			b.walkMatchArm(arm)
		}
	case *surface.IfExpr:
		if e == nil {
			return
		}
		b.walkExpr(e.Cond)
		b.walkBindingPattern(e.LetPat, false)
		b.walkExpr(e.LetExpr)
		b.walkBlock(e.Then)
		b.walkExpr(e.Else)
	case *surface.UnsafeExpr:
		if e == nil {
			return
		}
		b.walkBlock(e.Body)
	case *surface.Block:
		b.walkBlock(e)
	}
}

// classifyIdent applies the sema (layer 3) classification of an identifier use.
// Without sema info the lexer baseline (variable) stands.
func (b *stBuilder) classifyIdent(e *surface.Ident) {
	if b.info == nil {
		return
	}
	ii, ok := b.info.Idents[e]
	if !ok {
		return
	}
	switch ii.Kind {
	case typecheck.IdentFunc:
		b.setRoleAt(startOf(e), stFunction, 0)
	case typecheck.IdentBuiltin:
		b.setRoleAt(startOf(e), stFunction, modDefaultLibrary)
	case typecheck.IdentParam:
		b.setRoleAt(startOf(e), stParameter, modReadonly)
	case typecheck.IdentLocal:
		mods := uint32(0)
		if !ii.Mut {
			mods = modReadonly
		}
		b.setRoleAt(startOf(e), stVariable, mods)
	}
}

func (b *stBuilder) markModule(id *surface.Ident) {
	mods := uint32(0)
	if typecheck.IsPreludeModule(id.Name) {
		mods = modDefaultLibrary
	}
	b.setRoleAt(startOf(id), stNamespace, mods)
}

func (b *stBuilder) walkFieldInit(f *surface.FieldInit) {
	if f == nil {
		return
	}
	b.setRoleAt(startOf(f), stProperty, 0)
	b.walkExpr(f.Value)
}

func (b *stBuilder) walkClosureParam(p *surface.ClosureParam) {
	if p == nil {
		return
	}
	b.walkParamPattern(p.Pat)
	b.walkType(p.Type)
}

// walkParamPattern walks a closure parameter pattern, coloring every bound name
// as a parameter declaration (not a plain variable) — including the binders of a
// destructuring pattern such as |(a, b)|.
func (b *stBuilder) walkParamPattern(p surface.Pattern) {
	switch p := p.(type) {
	case *surface.BindPat:
		if p != nil {
			b.setRoleAt(startOf(p), stParameter, modDeclaration)
		}
	case *surface.TuplePat:
		if p != nil {
			for _, e := range p.Elems {
				b.walkParamPattern(e)
			}
		}
	case *surface.ConPat:
		if p != nil {
			b.walkConPath(p.Con)
			for _, a := range p.Args {
				b.walkParamPattern(a)
			}
			for _, f := range p.Fields {
				b.walkFieldPat(f)
			}
		}
	case *surface.SlicePat:
		if p != nil {
			for _, e := range p.Elems {
				b.walkParamPattern(e)
			}
			if p.HasRest && p.Rest != "" {
				b.setRole(p.Rest, startOf(p), stParameter, modDeclaration)
			}
		}
	case *surface.AsPat:
		if p != nil {
			b.setRoleAt(startOf(p), stParameter, modDeclaration)
			b.walkParamPattern(p.Pat)
		}
	default:
		b.walkPattern(p) // record / wildcard / literal: nothing param-specific to color
	}
}

func (b *stBuilder) walkMatchArm(a *surface.MatchArm) {
	if a == nil {
		return
	}
	b.walkPattern(a.Pat)
	b.walkExpr(a.Guard)
	b.walkExpr(a.Body)
}
