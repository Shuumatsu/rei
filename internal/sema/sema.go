// Package sema is the static-semantics engine (STATICS.md): it builds the
// program signature Σ (pass 1), then bidirectionally checks each declaration
// (pass 2), decorating expressions with their types for code generation.
//
// M3 implements the core of §7 (S-Lit, S-Var, S-App, S-Block, the Sub bridge),
// §8 (Let/LetMut), and §11 (D-Fn) for monomorphic functions over base types,
// plus built-in operator typing. ADTs, records, generics, interfaces, patterns
// beyond simple binders, places, and exhaustiveness arrive in later milestones.
package sema

import (
	"rei/internal/ast"
	"rei/internal/diag"
	"rei/internal/token"
	"rei/internal/types"
)

// Info carries the results of checking that code generation consumes.
type Info struct {
	// Types is the resolved type of each checked expression.
	Types map[ast.Expr]types.Type
	// FnScheme is the signature of each top-level function, by name (Σ).
	FnScheme map[string]*types.Scheme
	// Records names the declared record types (so codegen emits a struct).
	Records map[string]bool
	// Cons resolves each constructor expression and constructor pattern to its
	// owning ADT and variant, so codegen can emit the right struct / type-switch
	// case (needed especially for contextual `.C`, whose owner comes from typing).
	Cons map[ast.Node]*ConRef
}

// ConRef is the resolved owner/variant of a constructor occurrence.
type ConRef struct {
	ADT     string
	Variant string
}

// Check builds Σ and checks the module, returning decorations and diagnostics.
func Check(m *ast.Module) (*Info, *diag.Bag) {
	bag := &diag.Bag{}
	c := &checker{
		bag:     bag,
		sigma:   map[string]*types.Scheme{},
		records: map[string]*recordDef{},
		adts:    map[string]*adtDef{},
		info: &Info{
			Types:    map[ast.Expr]types.Type{},
			FnScheme: map[string]*types.Scheme{},
			Records:  map[string]bool{},
			Cons:     map[ast.Node]*ConRef{},
		},
	}
	c.collect(m) // pass 1
	c.check(m)   // pass 2
	return c.info, bag
}

type binding struct {
	typ types.Type
	mut bool
}

type checker struct {
	bag     *diag.Bag
	sigma   map[string]*types.Scheme // top-level function schemes
	records map[string]*recordDef    // record type definitions, by name
	adts    map[string]*adtDef       // ADT (sum type) definitions, by name
	info    *Info
	metaID  int
	scopes  []map[string]binding
	tvars   map[string]*types.Var // type variables in scope while resolving a decl
}

// adtDef is a declared sum type: its parameter variables and ordered variants.
type adtDef struct {
	name     string
	params   []*types.Var
	variants []*variantDef
}

type variantDef struct {
	name   string
	fields []types.Type // positional field types, referencing the adt's params
}

func (a *adtDef) variant(name string) (*variantDef, bool) {
	for _, v := range a.variants {
		if v.name == name {
			return v, true
		}
	}
	return nil, false
}

// recordDef is a declared record type: its parameter variables and ordered fields.
type recordDef struct {
	name   string
	params []*types.Var
	fields []fieldDef
}

type fieldDef struct {
	name string
	typ  types.Type
}

func (r *recordDef) field(name string) (fieldDef, bool) {
	for _, f := range r.fields {
		if f.name == name {
			return f, true
		}
	}
	return fieldDef{}, false
}

// builtins is a temporary minimal prelude so M3 programs can produce output.
// It is replaced by the real hybrid prelude in M9.
var builtins = map[string]*types.Scheme{
	"print_int":    types.Monotype(&types.Fn{Params: []types.Type{types.Int}, Result: types.Unit}),
	"print_string": types.Monotype(&types.Fn{Params: []types.Type{types.String}, Result: types.Unit}),
}

// IsBuiltin reports whether name is a temporary built-in function (used by codegen).
func IsBuiltin(name string) bool { _, ok := builtins[name]; return ok }

func (c *checker) fresh() *types.Meta { c.metaID++; return types.Fresh(c.metaID) }

// ---------------------------------------------------------------------------
// Pass 1 — collect Σ
// ---------------------------------------------------------------------------

func (c *checker) collect(m *ast.Module) {
	// Record/ADT type declarations first, so function signatures can refer to them.
	for _, d := range m.Decls {
		if td, ok := d.(*ast.TypeDecl); ok {
			c.collectType(td)
		}
	}
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok {
			c.collectFn(fn)
		}
	}
}

func (c *checker) collectFn(fn *ast.FnDecl) {
	c.tvars = typeParamsOf(fn)
	defer func() { c.tvars = nil }()
	params := make([]types.Type, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = c.resolveType(p.Type)
	}
	sch := types.Monotype(&types.Fn{Params: params, Result: c.resolveType(fn.Result)})
	if _, dup := c.sigma[fn.Name]; dup {
		start, _ := fn.Span()
		c.bag.Errorf(start, "function %q is already declared", fn.Name)
	}
	c.sigma[fn.Name] = sch
	c.info.FnScheme[fn.Name] = sch
}

// typeParamsOf gathers a function's implicit type variables. In M3/M4 a function
// has no explicit type parameters; its where-clause variables become rigid Vars
// (fully exercised in M6).
func typeParamsOf(fn *ast.FnDecl) map[string]*types.Var {
	tv := map[string]*types.Var{}
	for _, b := range fn.Where {
		if _, ok := tv[b.Var]; !ok {
			tv[b.Var] = &types.Var{Name: b.Var}
		}
	}
	return tv
}

func (c *checker) collectType(td *ast.TypeDecl) {
	params := make([]*types.Var, len(td.Params))
	c.tvars = map[string]*types.Var{}
	for i, p := range td.Params {
		v := &types.Var{Name: p}
		params[i] = v
		c.tvars[p] = v
	}
	defer func() { c.tvars = nil }()

	switch body := td.Body.(type) {
	case *ast.RecordBody:
		def := &recordDef{name: td.Name, params: params}
		for _, f := range body.Fields {
			def.fields = append(def.fields, fieldDef{name: f.Name, typ: c.resolveType(f.Type)})
		}
		if c.typeExists(td.Name) {
			start, _ := td.Span()
			c.bag.Errorf(start, "type %q is already declared", td.Name)
		}
		c.records[td.Name] = def
		c.info.Records[td.Name] = true
	case *ast.SumBody:
		def := &adtDef{name: td.Name, params: params}
		for _, v := range body.Variants {
			vd := &variantDef{name: v.Name}
			for _, f := range v.Fields {
				vd.fields = append(vd.fields, c.resolveType(f.Type))
			}
			if _, dup := def.variant(v.Name); dup {
				c.bag.Errorf(posOf(v), "duplicate variant %q in type %s", v.Name, td.Name)
			}
			def.variants = append(def.variants, vd)
		}
		if c.typeExists(td.Name) {
			start, _ := td.Span()
			c.bag.Errorf(start, "type %q is already declared", td.Name)
		}
		c.adts[td.Name] = def
	}
	// Type aliases are handled in a later milestone.
}

func (c *checker) typeExists(name string) bool {
	_, r := c.records[name]
	_, a := c.adts[name]
	return r || a
}

func posOf(n ast.Node) token.Pos {
	p, _ := n.Span()
	return p
}

// resolveType converts a surface type to a semantic type. M3 covers base types,
// references, function types, and tuples; other named types pass through as a
// Con and unknown type variables become rigid Vars (fully handled in M6).
func (c *checker) resolveType(t ast.Type) types.Type {
	switch t := t.(type) {
	case *ast.NamedType:
		if t.Module == "" && len(t.Args) == 0 {
			if base, ok := types.LookupBase(t.Name); ok {
				return base
			}
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = c.resolveType(a)
		}
		return &types.Con{Name: t.Name, Args: args}
	case *ast.VarType:
		if v, ok := c.tvars[t.Name]; ok {
			return v
		}
		return &types.Var{Name: t.Name}
	case *ast.RefType:
		return &types.Ref{Mut: t.Mut, Elem: c.resolveType(t.Elem)}
	case *ast.FnType:
		params := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = c.resolveType(p)
		}
		return &types.Fn{Params: params, Result: c.resolveType(t.Result)}
	case *ast.TupleType:
		elems := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = c.resolveType(e)
		}
		return &types.Tuple{Elems: elems}
	default:
		return c.fresh()
	}
}

// ---------------------------------------------------------------------------
// Pass 2 — check declarations
// ---------------------------------------------------------------------------

func (c *checker) check(m *ast.Module) {
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.FnDecl:
			c.checkFn(d)
		default:
			// Records/ADTs/interfaces/impls are checked in later milestones.
		}
	}
}

func (c *checker) checkFn(fn *ast.FnDecl) {
	sch := c.sigma[fn.Name]
	ft := sch.Type.(*types.Fn)
	c.pushScope()
	for i, p := range fn.Params {
		c.bind(p.Name, ft.Params[i], false)
	}
	c.checkExpr(fn.Body, ft.Result)
	c.popScope()
}

// ---------------------------------------------------------------------------
// Scopes
// ---------------------------------------------------------------------------

func (c *checker) pushScope() { c.scopes = append(c.scopes, map[string]binding{}) }
func (c *checker) popScope()  { c.scopes = c.scopes[:len(c.scopes)-1] }

func (c *checker) bind(name string, t types.Type, mut bool) {
	c.scopes[len(c.scopes)-1][name] = binding{typ: t, mut: mut}
}

func (c *checker) lookup(name string) (binding, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if b, ok := c.scopes[i][name]; ok {
			return b, true
		}
	}
	return binding{}, false
}

// ---------------------------------------------------------------------------
// Statements
// ---------------------------------------------------------------------------

func (c *checker) threadStmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.LetStmt:
		var t types.Type
		if s.Type != nil {
			t = c.resolveType(s.Type)
			c.checkExpr(s.Init, t)
		} else {
			t = c.synthExpr(s.Init)
		}
		c.bindPattern(s.Pat, t, s.Mut)
	case *ast.ExprStmt:
		c.synthExpr(s.X) // value discarded
	case *ast.AssignStmt:
		c.checkAssign(s)
	case *ast.UseStmt:
		start, _ := s.Span()
		c.bag.Errorf(start, "`use` is not yet supported (arrives in M10)")
	default:
		start, _ := s.Span()
		c.bag.Errorf(start, "unsupported statement")
	}
}

// bindPattern binds the names introduced by a pattern. M3 supports the simple
// binder and wildcard; richer patterns arrive with their milestones.
func (c *checker) bindPattern(p ast.Pattern, t types.Type, mut bool) {
	switch p := p.(type) {
	case *ast.BindPat:
		c.bind(p.Name, t, mut)
	case *ast.WildcardPat:
		// binds nothing
	default:
		start, _ := p.Span()
		c.bag.Errorf(start, "this pattern form is not yet supported in a binding")
	}
}

func (c *checker) checkAssign(s *ast.AssignStmt) {
	// M3: assignment to a simple mutable local; full places arrive in M7.
	lt := c.synthExpr(s.LValue)
	c.checkExpr(s.Value, lt)
	if id, ok := s.LValue.(*ast.Ident); ok {
		if b, found := c.lookup(id.Name); found && !b.mut {
			start, _ := s.Span()
			c.bag.Errorf(start, "cannot assign to immutable binding %q (declare it with `let mut`)", id.Name)
		}
	}
}

// ---------------------------------------------------------------------------
// Expressions — synthesis (⇒) and checking (⇐)
// ---------------------------------------------------------------------------

func (c *checker) record(e ast.Expr, t types.Type) types.Type {
	c.info.Types[e] = t
	return t
}

func (c *checker) checkExpr(e ast.Expr, expected types.Type) {
	switch e := e.(type) {
	case *ast.Block:
		c.checkBlock(e, expected)
		return
	case *ast.MatchExpr:
		c.checkMatch(e, expected)
		return
	case *ast.IfExpr:
		c.checkIf(e, expected)
		return
	case *ast.Constructor:
		if e.Con.Leading { // contextual .C resolves its owner from `expected` (C-DotCon)
			c.checkConstructorDot(e, expected)
			return
		}
	}
	got := c.synthExpr(e)
	if err := types.Unify(expected, got); err != nil {
		start, _ := e.Span()
		c.bag.Errorf(start, "%s", err)
	}
}

func (c *checker) synthExpr(e ast.Expr) types.Type {
	switch e := e.(type) {
	case *ast.Literal:
		return c.record(e, litType(e))
	case *ast.Ident:
		return c.record(e, c.synthIdent(e))
	case *ast.Paren:
		return c.record(e, c.synthExpr(e.X))
	case *ast.Ascription:
		t := c.resolveType(e.Type)
		c.checkExpr(e.X, t)
		return c.record(e, t)
	case *ast.Call:
		return c.record(e, c.synthCall(e))
	case *ast.Binary:
		return c.record(e, c.synthBinary(e))
	case *ast.Unary:
		return c.record(e, c.synthUnary(e))
	case *ast.Block:
		return c.record(e, c.synthBlock(e))
	case *ast.FieldAccess:
		return c.record(e, c.synthField(e))
	case *ast.RecordLit:
		return c.record(e, c.synthRecordLit(e))
	case *ast.RecordUpd:
		return c.record(e, c.synthRecordUpd(e))
	case *ast.Constructor:
		return c.synthConstructor(e)
	case *ast.MatchExpr:
		return c.synthMatch(e)
	case *ast.IfExpr:
		return c.synthIf(e)
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "this expression form is not yet supported")
		return c.fresh()
	}
}

// synthField types `e.f` against a record type (STATICS.md §7, S-Field).
func (c *checker) synthField(e *ast.FieldAccess) types.Type {
	rt := types.Force(c.synthExpr(e.Recv))
	// Look through a reference: field access auto-derefs (STATICS.md §10).
	if ref, ok := rt.(*types.Ref); ok {
		rt = types.Force(ref.Elem)
	}
	con, ok := rt.(*types.Con)
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot access field %q on non-record type %s", e.Name, rt)
		return c.fresh()
	}
	def, ok := c.records[con.Name]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "type %s has no fields", con.Name)
		return c.fresh()
	}
	fd, ok := def.field(e.Name)
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "record %s has no field %q", con.Name, e.Name)
		return c.fresh()
	}
	return types.Substitute(fd.typ, paramSub(def, con.Args))
}

// paramSub maps a record's parameter variables to the concrete arguments of a
// particular instance, for field-type substitution.
func paramSub(def *recordDef, args []types.Type) map[*types.Var]types.Type {
	sub := map[*types.Var]types.Type{}
	for i, v := range def.params {
		if i < len(args) {
			sub[v] = args[i]
		}
	}
	return sub
}

// synthRecordLit types `T { f: e, … }` (STATICS.md §7, record literal).
func (c *checker) synthRecordLit(e *ast.RecordLit) types.Type {
	def, ok := c.records[e.Type.Name]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "unknown record type %q", e.Type.Name)
		return c.fresh()
	}
	// Fresh instance: each parameter becomes a metavariable solved by the fields.
	args := make([]types.Type, len(def.params))
	sub := map[*types.Var]types.Type{}
	for i, v := range def.params {
		m := c.fresh()
		args[i] = m
		sub[v] = m
	}
	c.checkFieldInits(e.Fields, def, sub, e)
	return &types.Con{Name: def.name, Args: args}
}

// synthRecordUpd types `{ ..base, f: e, … }`; the type is the base's type.
func (c *checker) synthRecordUpd(e *ast.RecordUpd) types.Type {
	bt := types.Force(c.synthExpr(e.Base))
	con, ok := bt.(*types.Con)
	if !ok {
		start, _ := e.Base.Span()
		c.bag.Errorf(start, "record update requires a record, found %s", bt)
		return bt
	}
	def, ok := c.records[con.Name]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "type %s is not a record", con.Name)
		return bt
	}
	sub := paramSub(def, con.Args)
	for _, fi := range e.Fields {
		c.checkOneFieldInit(fi, def, sub)
	}
	return bt
}

func (c *checker) checkFieldInits(inits []*ast.FieldInit, def *recordDef, sub map[*types.Var]types.Type, e ast.Expr) {
	seen := map[string]bool{}
	for _, fi := range inits {
		seen[fi.Name] = true
		c.checkOneFieldInit(fi, def, sub)
	}
	for _, f := range def.fields {
		if !seen[f.name] {
			start, _ := e.Span()
			c.bag.Errorf(start, "missing field %q in %s literal", f.name, def.name)
		}
	}
}

func (c *checker) checkOneFieldInit(fi *ast.FieldInit, def *recordDef, sub map[*types.Var]types.Type) {
	fd, ok := def.field(fi.Name)
	if !ok {
		start, _ := fi.Span()
		c.bag.Errorf(start, "record %s has no field %q", def.name, fi.Name)
		return
	}
	want := types.Substitute(fd.typ, sub)
	if fi.Value != nil {
		c.checkExpr(fi.Value, want)
		return
	}
	// Field-punning shorthand `{ x }` ≡ `{ x: x }`.
	if b, found := c.lookup(fi.Name); found {
		if err := types.Unify(want, b.typ); err != nil {
			start, _ := fi.Span()
			c.bag.Errorf(start, "%s", err)
		}
	} else {
		start, _ := fi.Span()
		c.bag.Errorf(start, "undefined name %q in field shorthand", fi.Name)
	}
}

func (c *checker) synthIdent(e *ast.Ident) types.Type {
	if b, ok := c.lookup(e.Name); ok {
		return b.typ
	}
	if sch, ok := c.sigma[e.Name]; ok {
		return c.instantiate(sch)
	}
	if sch, ok := builtins[e.Name]; ok {
		return c.instantiate(sch)
	}
	start, _ := e.Span()
	c.bag.Errorf(start, "undefined name %q", e.Name)
	return c.fresh()
}

// instantiate replaces a scheme's quantified variables with fresh metas. M3
// schemes are monomorphic, so this is usually the identity.
func (c *checker) instantiate(sch *types.Scheme) types.Type {
	if len(sch.Vars) == 0 {
		return sch.Type
	}
	sub := map[*types.Var]types.Type{}
	for _, v := range sch.Vars {
		sub[v] = c.fresh()
	}
	return types.Substitute(sch.Type, sub)
}

func (c *checker) synthCall(e *ast.Call) types.Type {
	ft := types.Force(c.synthExpr(e.Fn))
	fn, ok := ft.(*types.Fn)
	if !ok {
		start, _ := e.Fn.Span()
		c.bag.Errorf(start, "this value is not callable (type %s)", ft)
		return c.fresh()
	}
	if len(e.Args) != len(fn.Params) {
		start, _ := e.Span()
		c.bag.Errorf(start, "wrong number of arguments: expected %d, found %d", len(fn.Params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(fn.Params) {
			c.checkExpr(arg, fn.Params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return fn.Result
}

func (c *checker) synthBinary(e *ast.Binary) types.Type {
	switch e.Op {
	case token.PLUS, token.MINUS, token.STAR, token.SLASH, token.PERCENT:
		lt := c.synthExpr(e.Left)
		c.checkExpr(e.Right, lt)
		c.requireNumeric(e, lt)
		return lt
	case token.AMP, token.PIPE, token.CARET, token.SHL, token.SHR:
		c.checkExpr(e.Left, types.Int)
		c.checkExpr(e.Right, types.Int)
		return types.Int
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		lt := c.synthExpr(e.Left)
		c.checkExpr(e.Right, lt)
		return types.Bool
	case token.ANDAND, token.OROR:
		c.checkExpr(e.Left, types.Bool)
		c.checkExpr(e.Right, types.Bool)
		return types.Bool
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported binary operator %s", e.Op)
		return c.fresh()
	}
}

func (c *checker) requireNumeric(e ast.Expr, t types.Type) {
	if con, ok := types.Force(t).(*types.Con); ok && (con.Name == "Int" || con.Name == "Float") {
		return
	}
	if _, ok := types.Force(t).(*types.Meta); ok {
		return // unconstrained; let a later use pin it
	}
	start, _ := e.Span()
	c.bag.Errorf(start, "arithmetic requires Int or Float, found %s", types.Force(t))
}

func (c *checker) synthUnary(e *ast.Unary) types.Type {
	switch e.Op {
	case token.MINUS:
		t := c.synthExpr(e.X)
		c.requireNumeric(e, t)
		return t
	case token.BANG:
		c.checkExpr(e.X, types.Bool)
		return types.Bool
	case token.STAR: // deref
		t := types.Force(c.synthExpr(e.X))
		if ref, ok := t.(*types.Ref); ok {
			return ref.Elem
		}
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot dereference a non-reference (type %s)", t)
		return c.fresh()
	case token.AMP:
		return &types.Ref{Mut: e.Mut, Elem: c.synthExpr(e.X)}
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported unary operator %s", e.Op)
		return c.fresh()
	}
}

// ---------------------------------------------------------------------------
// Blocks (STATICS.md §8, S-Block) — value is the trailing expression
// ---------------------------------------------------------------------------

func (c *checker) checkBlock(b *ast.Block, expected types.Type) {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	for i, s := range b.Stmts {
		if i == last && hasValue {
			c.checkExpr(s.(*ast.ExprStmt).X, expected)
		} else {
			c.threadStmt(s)
		}
	}
	if !hasValue {
		if err := types.Unify(expected, types.Unit); err != nil {
			start, _ := b.Span()
			c.bag.Errorf(start, "block with no final expression has type Unit, but %s was expected", expected)
		}
	}
	c.record(b, expected)
}

func (c *checker) synthBlock(b *ast.Block) types.Type {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	var result types.Type = types.Unit
	for i, s := range b.Stmts {
		if i == last && hasValue {
			result = c.synthExpr(s.(*ast.ExprStmt).X)
		} else {
			c.threadStmt(s)
		}
	}
	return c.record(b, result)
}

func isExprStmt(s ast.Stmt) bool {
	_, ok := s.(*ast.ExprStmt)
	return ok
}

func litType(l *ast.Literal) types.Type {
	switch l.Kind {
	case token.INT:
		return types.Int
	case token.FLOAT:
		return types.Float
	case token.STRING:
		return types.String
	case token.BYTE:
		return types.Byte
	case token.TRUE, token.FALSE:
		return types.Bool
	default:
		return types.Unit // ()
	}
}
