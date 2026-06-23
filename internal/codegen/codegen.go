// Package codegen translates checked rei (the decorated surface AST plus
// sema.Info) into Go source. It builds a real Go syntax tree (go/ast) and prints
// it with go/format, so the output is gofmt-clean and go/printer supplies exactly
// the parentheses each expression requires (DYNAMICS.md).
//
// Generated code does not carry `//line` directives: Go compiler errors and
// runtime panics report positions in the generated `.go`, not the originating
// `.rei`. (Front-end diagnostics still point at `.rei` source via internal/diag.)
//
// Records, ADTs, generics, tuples, references, and `use` are covered; blocks use
// result-placement (§4) and control-flow used as a value is lowered to an
// immediately-invoked function literal.
package codegen

import (
	"fmt"
	goast "go/ast"
	"go/format"
	gotoken "go/token"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"rei/internal/ast"
	"rei/internal/sema"
	"rei/internal/token"
	"rei/internal/types"
)

type emitter struct {
	info           *sema.Info
	imports        map[string]bool
	fns            map[string]*ast.FnDecl    // for resolving function references
	variants       map[string]*ast.Variant   // "ADT.Variant" -> variant (field names/order)
	adtVariants    map[string][]*ast.Variant // ADT name -> variants in declaration order
	typeParamNames map[string][]string       // type name -> its parameter names
	implements     map[string][]string       // type name -> interfaces it implements
	foreignImport  map[string]string         // imported rei module's Go pkg name -> import path
	tmp            int                       // counter for generated temporaries
	scopes         []map[string]string       // shadow-renaming scope stack (DYNAMICS.md §5)
	shadowN        int

	// Runtime usage tracking, to emit only the prelude the program needs.
	usedOption  bool
	usedResult  bool
	usedShow    bool // the program uses debug.print/printf, so emit reiShow
	usedTuples  map[int]bool
	usedModuleF map[string]bool // "option.then", "list.map", …
}

func (e *emitter) freshTmp() string {
	e.tmp++
	return fmt.Sprintf("__m%d", e.tmp)
}

// Emit produces gofmt-clean Go source for a checked module. The returned string
// is formatted; on a formatting failure the unformatted source is returned with
// the error so the caller can show what was generated. (file is retained for API
// compatibility; codegen no longer threads source positions into the output.)
func Emit(file string, m *ast.Module, info *sema.Info) (string, error) {
	return EmitPackage(file, m, info, packageName(m))
}

// newEmitter builds an emitter for module m, registering its declarations (and
// any imported rei modules' exported types) so constructor/match/field codegen
// can resolve names. It does not emit anything yet.
func newEmitter(m *ast.Module, info *sema.Info) *emitter {
	e := &emitter{
		info:           info,
		imports:        map[string]bool{},
		fns:            map[string]*ast.FnDecl{},
		variants:       map[string]*ast.Variant{},
		adtVariants:    map[string][]*ast.Variant{},
		typeParamNames: map[string][]string{},
		implements:     map[string][]string{},
		foreignImport:  map[string]string{},
		usedTuples:     map[int]bool{},
		usedModuleF:    map[string]bool{},
	}
	// Built-in ADT variants, so constructor/match codegen resolves Option/Result.
	e.variants["Option.Some"] = &ast.Variant{Name: "Some", Fields: []*ast.Field{{Name: "value"}}}
	e.variants["Option.None"] = &ast.Variant{Name: "None"}
	e.variants["Result.Ok"] = &ast.Variant{Name: "Ok", Fields: []*ast.Field{{Name: "value"}}}
	e.variants["Result.Err"] = &ast.Variant{Name: "Err", Fields: []*ast.Field{{Name: "error"}}}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.FnDecl:
			e.fns[d.Name] = d
		case *ast.TypeDecl:
			e.typeParamNames[d.Name] = d.Params
			if sum, ok := d.Body.(*ast.SumBody); ok {
				e.adtVariants[d.Name] = sum.Variants
				for _, v := range sum.Variants {
					e.variants[d.Name+"."+v.Name] = v
				}
			}
		case *ast.ImplDecl:
			if d.Iface != nil {
				e.implements[d.Type.Name] = append(e.implements[d.Type.Name], d.Iface.Name)
			}
		}
	}
	// Imported rei modules: register their exported types under Go-qualified
	// names (e.g. "geom.Shape") so cross-module construction and matching resolve
	// variant/field names, and record each module's import path so a qualified
	// reference can pull in its package on demand.
	for _, mod := range info.ReiModules {
		e.foreignImport[mod.GoPkgName] = mod.GoImportPath
		for _, td := range mod.TypeDecls {
			q := mod.GoPkgName + "." + td.Name
			e.typeParamNames[q] = td.Params
			if sum, ok := td.Body.(*ast.SumBody); ok {
				e.adtVariants[q] = sum.Variants
				for _, v := range sum.Variants {
					e.variants[q+"."+v.Name] = v
				}
			}
		}
	}
	return e
}

// EmitPackage is Emit with an explicit Go package name. The project builder uses
// it so each rei module emits its own Go package (named after the module) while
// the entry module stays `package main`.
func EmitPackage(file string, m *ast.Module, info *sema.Info, pkgName string) (string, error) {
	e := newEmitter(m, info)

	var decls []goast.Decl
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			decls = append(decls, e.typeDecl(d)...)
		case *ast.InterfaceDecl:
			decls = append(decls, e.interfaceDecl(d))
		case *ast.ImplDecl:
			decls = append(decls, e.implDecl(d)...)
		case *ast.FnDecl:
			decls = append(decls, e.fn(d))
		}
	}

	// Render each top-level declaration independently and separate them with a
	// blank line: go/printer does not insert blank lines between synthetic
	// (position-less) declarations, so we do it here. The final format.Source
	// pass canonicalizes spacing, parentheses, and import grouping.
	fset := gotoken.NewFileSet()
	var body strings.Builder
	for i, d := range decls {
		if i > 0 {
			body.WriteString("\n\n")
		}
		if err := format.Node(&body, fset, d); err != nil {
			return "", fmt.Errorf("internal error: could not print generated declaration: %w", err)
		}
	}

	runtime := e.runtime() // computes usage; must run before assembling imports

	var out strings.Builder
	fmt.Fprintf(&out, "package %s\n\n", pkgName)
	if len(e.imports) > 0 {
		imps := make([]string, 0, len(e.imports))
		for imp := range e.imports {
			imps = append(imps, imp)
		}
		sort.Strings(imps)
		out.WriteString("import (\n")
		for _, imp := range imps {
			fmt.Fprintf(&out, "\t%q\n", imp)
		}
		out.WriteString(")\n\n")
	}
	out.WriteString(runtime)
	out.WriteString(body.String())
	out.WriteString("\n")

	src := out.String()
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return src, fmt.Errorf("internal error: generated Go did not parse: %w", err)
	}
	return string(formatted), nil
}

// packageName is `main` when the module defines a `main` function, else a library
// package so that a main-less module still builds.
func packageName(m *ast.Module) string {
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok && fn.Name == "main" {
			return "main"
		}
	}
	return "reiout"
}

// typeDecl emits a record type as a Go struct (DYNAMICS.md §3). ADTs are encoded
// as a sealed interface plus per-variant structs; aliases arrive in a later
// milestone.
func (e *emitter) typeDecl(td *ast.TypeDecl) []goast.Decl {
	var decls []goast.Decl
	switch body := td.Body.(type) {
	case *ast.RecordBody:
		fields := &goast.FieldList{}
		for _, f := range body.Fields {
			fields.List = append(fields.List, field(exported(f.Name), goTypeAST(f.Type)))
		}
		decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name:       ident(td.Name),
			TypeParams: typeParamClause(td.Params),
			Type:       &goast.StructType{Fields: fields},
		}}})
	case *ast.SumBody:
		decls = append(decls, e.adtDecl(td, body)...)
	}
	if len(td.Derives) > 0 {
		decls = append(decls, e.deriveMethods(td)...)
	}
	return decls
}

// interfaceDecl emits a Go interface; a rei `fn m(self,…) -> r` becomes the Go
// method `M(…) r` (the self receiver is implicit in Go interfaces).
func (e *emitter) interfaceDecl(id *ast.InterfaceDecl) goast.Decl {
	methods := &goast.FieldList{}
	for _, ms := range id.Methods {
		params := &goast.FieldList{}
		for _, p := range ms.Params {
			params.List = append(params.List, &goast.Field{Type: goTypeAST(p.Type)})
		}
		ft := &goast.FuncType{Params: params}
		if !isUnitType(ms.Result) {
			ft.Results = results(goTypeAST(ms.Result))
		}
		methods.List = append(methods.List, field(exported(ms.Name), ft))
	}
	return &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(id.Name),
		TypeParams: typeParamClause(id.Params),
		Type:       &goast.InterfaceType{Methods: methods},
	}}}
}

// implDecl emits an impl block's methods. For a record the methods attach
// directly to the struct. For an ADT — which is a Go interface that cannot carry
// methods — each method becomes a shared function plus a thin per-variant method
// that delegates to it, so every variant satisfies the implemented interface.
func (e *emitter) implDecl(id *ast.ImplDecl) []goast.Decl {
	owner := id.Type.Name
	if e.isADTName(owner) {
		return e.implDeclADT(id, owner)
	}
	params := e.typeParamNames[owner]
	var decls []goast.Decl
	for _, m := range id.Methods {
		e.pushScope()
		e.declare("self")
		for _, p := range m.Params {
			e.declare(p.Name)
		}
		fd := &goast.FuncDecl{
			Recv: &goast.FieldList{List: []*goast.Field{field("self", recvType(m.Recv, owner, params))}},
			Name: ident(exported(m.Name)),
			Type: &goast.FuncType{Params: e.methodParams(m)},
			Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result)},
		}
		if !isUnitType(m.Result) {
			fd.Type.Results = results(goTypeAST(m.Result))
		}
		decls = append(decls, fd)
		e.popScope()
	}
	return decls
}

func (e *emitter) implDeclADT(id *ast.ImplDecl, owner string) []goast.Decl {
	params := e.typeParamNames[owner]
	var decls []goast.Decl
	for _, m := range id.Methods {
		shared := "reimethod_" + owner + "_" + m.Name
		// Shared body: self is the ADT interface value.
		e.pushScope()
		e.declare("self")
		for _, p := range m.Params {
			e.declare(p.Name)
		}
		sharedParams := &goast.FieldList{List: []*goast.Field{
			field("self", instantiate(ident(owner), typeParamArgs(params))),
		}}
		sharedParams.List = append(sharedParams.List, e.methodParams(m).List...)
		sharedFn := &goast.FuncDecl{
			Name: ident(shared),
			Type: &goast.FuncType{TypeParams: typeParamClause(params), Params: sharedParams},
			Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result)},
		}
		if !isUnitType(m.Result) {
			sharedFn.Type.Results = results(goTypeAST(m.Result))
		}
		decls = append(decls, sharedFn)
		e.popScope()

		// Per-variant delegating methods (declaration order).
		for _, v := range e.ownerVariants(owner) {
			callArgs := []goast.Expr{ident("self")}
			for _, p := range m.Params {
				callArgs = append(callArgs, ident(goSafe(p.Name)))
			}
			callExpr := call(instantiate(ident(shared), typeParamArgs(params)), callArgs...)
			var stmt goast.Stmt
			if isUnitType(m.Result) {
				stmt = &goast.ExprStmt{X: callExpr}
			} else {
				stmt = ret(callExpr)
			}
			fd := &goast.FuncDecl{
				Recv: &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(owner+v.Name), typeParamArgs(params)))}},
				Name: ident(exported(m.Name)),
				Type: &goast.FuncType{Params: e.methodParams(m)},
				Body: &goast.BlockStmt{List: []goast.Stmt{stmt}},
			}
			if !isUnitType(m.Result) {
				fd.Type.Results = results(goTypeAST(m.Result))
			}
			decls = append(decls, fd)
		}
	}
	return decls
}

// methodParams renders a method's explicit parameters (the self receiver is
// emitted separately). Names use goSafe directly since each method opens a fresh
// scope, so the first binding of a name is never renamed.
func (e *emitter) methodParams(m *ast.Method) *goast.FieldList {
	fl := &goast.FieldList{}
	for _, p := range m.Params {
		fl.List = append(fl.List, field(goSafe(p.Name), goTypeAST(p.Type)))
	}
	return fl
}

// ownerVariants returns an ADT's variants in declaration order.
func (e *emitter) ownerVariants(owner string) []*ast.Variant {
	return e.adtVariants[owner]
}

func (e *emitter) isADTName(name string) bool {
	for k := range e.variants {
		if strings.HasPrefix(k, name+".") {
			return true
		}
	}
	return false
}

// recvType renders a method receiver type: a value receiver for `self`, a pointer
// for `&self`/`&mut self` (the read/write distinction is erased). Receiver type
// parameters (for a method on a generic type) are bound by the instantiation.
func recvType(r ast.Receiver, owner string, params []string) goast.Expr {
	base := instantiate(ident(owner), typeParamArgs(params))
	if r == ast.RecvRef || r == ast.RecvRefMut {
		return &goast.StarExpr{X: base}
	}
	return base
}

// blockAST emits a method/function body block using the declared (surface) result
// type, since impl methods are not in info.FnScheme. The caller owns the
// parameter+body scope.
func (e *emitter) blockAST(b *ast.Block, result ast.Type) []goast.Stmt {
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	var out []goast.Stmt
	for i, s := range b.Stmts {
		if i == last && hasValue {
			x := s.(*ast.ExprStmt).X
			if isUnitType(result) {
				out = append(out, &goast.ExprStmt{X: e.expr(x)})
			} else {
				out = append(out, ret(e.expr(x)))
			}
			continue
		}
		out = append(out, e.stmt(s, b.Stmts[i+1:])...)
	}
	return out
}

func isUnitType(t ast.Type) bool {
	n, ok := t.(*ast.NamedType)
	return ok && n.Module == "" && len(n.Args) == 0 && n.Name == "Unit"
}

// deriveMethods emits Go methods for a type's derive(...) clause. Show, Eq, and
// Clone need generated bodies; Comparable/Ord/Hash are satisfied by Go's native
// comparability/ordering and only contribute capabilities (handled in the
// checker), so they need no method here.
func (e *emitter) deriveMethods(td *ast.TypeDecl) []goast.Decl {
	recv := func() *goast.FieldList {
		return &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(td.Name), typeParamArgs(td.Params)))}}
	}
	recvT := func() goast.Expr { return instantiate(ident(td.Name), typeParamArgs(td.Params)) }
	var decls []goast.Decl
	for _, d := range td.Derives {
		switch d {
		case "Show":
			e.imports["fmt"] = true
			decls = append(decls, &goast.FuncDecl{
				Recv: recv(), Name: ident("Show"),
				Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(ident("string"))},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(qualified("fmt", "Sprintf"), strLit("%v"), ident("self")))}},
			})
		case "Eq":
			e.imports["reflect"] = true
			decls = append(decls, &goast.FuncDecl{
				Recv: recv(), Name: ident("Eq"),
				Type: &goast.FuncType{Params: &goast.FieldList{List: []*goast.Field{field("o", recvT())}}, Results: results(ident("bool"))},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(qualified("reflect", "DeepEqual"), ident("self"), ident("o")))}},
			})
		case "Clone":
			decls = append(decls, &goast.FuncDecl{
				Recv: recv(), Name: ident("Clone"),
				Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(recvT())},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(ident("self"))}},
			})
		}
	}
	return decls
}

// methodCall emits `recv.M(args)`; Go auto-addresses an addressable receiver for
// pointer-receiver methods, so the auto-&/&mut of STATICS.md §10 needs no
// explicit wrapping here.
func (e *emitter) methodCall(x *ast.MethodCall) goast.Expr {
	if id, ok := x.Recv.(*ast.Ident); ok {
		if id.Name == "debug" {
			return e.debugCall(x)
		}
		if isPreludeModuleName(id.Name) {
			return e.moduleCall(id.Name, x)
		}
		if mod := e.info.ReiModules[id.Name]; mod != nil {
			e.imports[mod.GoImportPath] = true
			return call(qualified(mod.GoPkgName, exported(x.Name)), e.exprs(x.Args)...)
		}
		if pkg := e.info.FFI[id.Name]; pkg != nil {
			return e.ffiCall(pkg, x)
		}
	}
	return call(sel(e.expr(x.Recv), exported(x.Name)), e.exprs(x.Args)...)
}

// adtDecl emits a sealed interface plus one struct per variant (DYNAMICS.md §3).
// The unexported isD() marker makes the variant set closed, which is what the
// match-totality theorem relies on.
func (e *emitter) adtDecl(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	var decls []goast.Decl
	// The ADT's interface embeds every interface implemented for it, so an ADT
	// value is usable where those interfaces are expected (DYNAMICS.md §3).
	methods := &goast.FieldList{List: []*goast.Field{
		{Names: []*goast.Ident{ident("is" + td.Name)}, Type: &goast.FuncType{Params: &goast.FieldList{}}},
	}}
	for _, iface := range e.implements[td.Name] {
		methods.List = append(methods.List, &goast.Field{Type: ident(iface)})
	}
	decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(td.Name),
		TypeParams: typeParamClause(td.Params),
		Type:       &goast.InterfaceType{Methods: methods},
	}}})
	for _, v := range sum.Variants {
		structName := td.Name + v.Name
		fields := &goast.FieldList{}
		for _, f := range v.Fields {
			fields.List = append(fields.List, field(exported(f.Name), goTypeAST(f.Type)))
		}
		decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name:       ident(structName),
			TypeParams: typeParamClause(td.Params),
			Type:       &goast.StructType{Fields: fields},
		}}})
		// The receiver mentions the type parameters so the method is on the
		// generic struct.
		decls = append(decls, &goast.FuncDecl{
			Recv: &goast.FieldList{List: []*goast.Field{{Type: instantiate(ident(structName), typeParamArgs(td.Params))}}},
			Name: ident("is" + td.Name),
			Type: &goast.FuncType{Params: &goast.FieldList{}},
			Body: &goast.BlockStmt{},
		})
	}
	return decls
}

// typeParamArgs renders the `[A, B]` instantiation of a generic type's own
// parameters (used on method receivers), as a list of type-argument expressions.
func typeParamArgs(params []string) []goast.Expr {
	if len(params) == 0 {
		return nil
	}
	args := make([]goast.Expr, len(params))
	for i, p := range params {
		args[i] = ident(exported(p))
	}
	return args
}

// typeParams renders a function's Go type-parameter clause from its scheme,
// mapping rei capability bounds to Go constraints (DYNAMICS.md §2). Returns nil
// for a monomorphic function.
func (e *emitter) typeParams(sch *types.Scheme) *goast.FieldList {
	if len(sch.Vars) == 0 {
		return nil
	}
	fl := &goast.FieldList{}
	for _, v := range sch.Vars {
		fl.List = append(fl.List, field(exported(v.Name), e.goConstraint(sch.Bounds[v])))
	}
	return fl
}

// goConstraint maps a set of rei capabilities to a Go constraint. Comparable/Eq/
// Hash become `comparable`; Ord becomes `cmp.Ordered`; richer interface-backed
// capabilities (Show, Clone, user interfaces) are refined in M8.
func (e *emitter) goConstraint(caps []string) goast.Expr {
	if len(caps) == 0 {
		return ident("any")
	}
	var terms []goast.Expr
	seen := map[string]bool{}
	add := func(name string, expr goast.Expr) {
		if !seen[name] {
			seen[name] = true
			terms = append(terms, expr)
		}
	}
	for _, cap := range caps {
		switch cap {
		case "Ord":
			e.imports["cmp"] = true
			add("cmp.Ordered", qualified("cmp", "Ordered"))
		case "Comparable", "Eq", "Hash":
			add("comparable", ident("comparable"))
		}
	}
	switch len(terms) {
	case 0:
		return ident("any")
	case 1:
		return terms[0]
	default:
		methods := &goast.FieldList{}
		for _, t := range terms {
			methods.List = append(methods.List, &goast.Field{Type: t})
		}
		return &goast.InterfaceType{Methods: methods}
	}
}

// typeParamClause renders `[A any, B any]` for a record/ADT/function's parameters,
// or nil for a non-generic declaration.
func typeParamClause(params []string) *goast.FieldList {
	if len(params) == 0 {
		return nil
	}
	fl := &goast.FieldList{}
	for _, p := range params {
		fl.List = append(fl.List, field(exported(p), ident("any")))
	}
	return fl
}

func (e *emitter) fn(fn *ast.FnDecl) goast.Decl {
	sch := e.info.FnScheme[fn.Name]
	result := sch.Type.(*types.Fn)

	e.pushScope()
	defer e.popScope()
	params := &goast.FieldList{}
	for i, p := range fn.Params {
		params.List = append(params.List, field(e.declare(p.Name), e.goType(result.Params[i])))
	}
	ft := &goast.FuncType{TypeParams: e.typeParams(sch), Params: params}
	if !types.IsUnit(result.Result) {
		ft.Results = results(e.goType(result.Result))
	}
	return &goast.FuncDecl{
		Name: ident(goFuncName(fn)),
		Type: ft,
		Body: &goast.BlockStmt{List: e.blockStmts(fn.Body, result.Result)}, // body shares the parameter scope
	}
}

// block emits a nested block, which is its own Go scope.
func (e *emitter) block(b *ast.Block, expected types.Type) []goast.Stmt {
	e.pushScope()
	defer e.popScope()
	return e.blockStmts(b, expected)
}

// blockStmts emits a block's statements without opening a new scope — used for a
// function/method body, which in Go shares the parameters' scope. The block's
// trailing expression becomes a `return` (or a bare statement when the expected
// type is Unit), per result-placement (DYNAMICS.md §4).
func (e *emitter) blockStmts(b *ast.Block, expected types.Type) []goast.Stmt {
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	var out []goast.Stmt
	for i, s := range b.Stmts {
		if u, ok := s.(*ast.UseStmt); ok {
			return append(out, e.useStmt(u, expected)...) // the use (and its continuation) is the block's tail
		}
		if i == last && hasValue {
			out = append(out, e.tailStmt(s.(*ast.ExprStmt).X, expected)...)
			continue
		}
		out = append(out, e.stmt(s, b.Stmts[i+1:])...)
	}
	return out
}

// tailStmt emits a trailing value position: a `return`, or a bare expression
// statement when the surrounding type is Unit.
func (e *emitter) tailStmt(x ast.Expr, expected types.Type) []goast.Stmt {
	if types.IsUnit(expected) || expected == nil {
		return []goast.Stmt{&goast.ExprStmt{X: e.expr(x)}}
	}
	return []goast.Stmt{ret(e.expr(x))}
}

// useStmt emits a `use`. The recognized Result/Option combinators become an
// early return (DYNAMICS.md §5); any other callback uses the general desugaring
// (a trailing closure), which is semantically identical (DYNAMICS.md §8.4).
func (e *emitter) useStmt(u *ast.UseStmt, expected types.Type) []goast.Stmt {
	info := e.info.Uses[u]
	if info == nil {
		return []goast.Stmt{rawStmt("// use: unresolved")}
	}
	if info.Module != "" {
		return e.useEarlyReturn(info, expected)
	}
	return e.tailStmt(info.Call, expected)
}

// stmt emits one statement; rest is the statements that follow it in the block,
// used to detect (and mask) unused `let` bindings, which Go rejects.
func (e *emitter) stmt(s ast.Stmt, rest []ast.Stmt) []goast.Stmt {
	switch s := s.(type) {
	case *ast.LetStmt:
		switch p := s.Pat.(type) {
		case *ast.BindPat:
			rhs := e.expr(s.Init)       // evaluate before declaring, so a shadowing
			goName := e.declare(p.Name) // RHS reference resolves to the old binding
			out := []goast.Stmt{define(ident(goName), rhs)}
			if !mentionsAny(p.Name, rest) {
				out = append(out, blank(ident(goName))) // rei allows unused bindings; Go does not
			}
			return out
		case *ast.WildcardPat:
			return []goast.Stmt{blank(e.expr(s.Init))}
		case *ast.TuplePat:
			tmp := e.freshTmp()
			out := []goast.Stmt{define(ident(tmp), e.expr(s.Init))}
			return append(out, e.bindTuplePat(p, ident(tmp))...)
		default:
			return []goast.Stmt{rawStmt("/* unsupported let pattern */")}
		}
	case *ast.ExprStmt:
		return []goast.Stmt{&goast.ExprStmt{X: e.expr(s.X)}}
	case *ast.AssignStmt:
		return []goast.Stmt{&goast.AssignStmt{
			Lhs: []goast.Expr{e.expr(s.LValue)},
			Tok: assignToks[s.Op],
			Rhs: []goast.Expr{e.expr(s.Value)},
		}}
	default:
		return []goast.Stmt{rawStmt("/* unsupported statement */")}
	}
}

func mentionsAny(name string, stmts []ast.Stmt) bool {
	for _, s := range stmts {
		if mentionsStmt(name, s) {
			return true
		}
	}
	return false
}

func mentionsStmt(name string, s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.LetStmt:
		return mentions(name, s.Init)
	case *ast.ExprStmt:
		return mentions(name, s.X)
	case *ast.AssignStmt:
		return mentions(name, s.LValue) || mentions(name, s.Value)
	case *ast.UseStmt:
		return mentions(name, s.Call)
	case *ast.Block:
		return mentionsAny(name, s.Stmts)
	}
	return false
}

// mentions reports whether expression x reads the identifier name. It is a
// conservative read-scan (shadowing is handled precisely by M10's rename pass).
func mentions(name string, x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.Ident:
		return x.Name == name
	case *ast.Paren:
		return mentions(name, x.X)
	case *ast.Ascription:
		return mentions(name, x.X)
	case *ast.Unary:
		return mentions(name, x.X)
	case *ast.Binary:
		return mentions(name, x.Left) || mentions(name, x.Right)
	case *ast.Pipe:
		return mentions(name, x.Left) || mentions(name, x.Right)
	case *ast.Call:
		return mentions(name, x.Fn) || mentionsExprs(name, x.Args)
	case *ast.Index:
		return mentions(name, x.Recv) || mentions(name, x.Index)
	case *ast.FieldAccess:
		return mentions(name, x.Recv)
	case *ast.TupleField:
		return mentions(name, x.Recv)
	case *ast.MethodCall:
		return mentions(name, x.Recv) || mentionsExprs(name, x.Args)
	case *ast.TupleLit:
		return mentionsExprs(name, x.Elems)
	case *ast.ListLit:
		return mentionsExprs(name, x.Elems) || (x.Tail != nil && mentions(name, x.Tail))
	case *ast.Constructor:
		return mentionsExprs(name, x.Args)
	case *ast.Closure:
		return mentions(name, x.Body)
	case *ast.UnsafeExpr:
		return mentionsAny(name, x.Body.Stmts)
	case *ast.Block:
		return mentionsAny(name, x.Stmts)
	case *ast.IfExpr:
		if x.Cond != nil && mentions(name, x.Cond) {
			return true
		}
		if x.LetExpr != nil && mentions(name, x.LetExpr) {
			return true
		}
		if x.Then != nil && mentionsAny(name, x.Then.Stmts) {
			return true
		}
		return x.Else != nil && mentions(name, x.Else)
	case *ast.MatchExpr:
		if mentions(name, x.Scrutinee) {
			return true
		}
		for _, arm := range x.Arms {
			if mentions(name, arm.Body) || (arm.Guard != nil && mentions(name, arm.Guard)) {
				return true
			}
		}
		return false
	case *ast.RecordLit:
		return mentionsFields(name, x.Fields)
	case *ast.RecordUpd:
		return mentions(name, x.Base) || mentionsFields(name, x.Fields)
	}
	return false
}

func mentionsExprs(name string, xs []ast.Expr) bool {
	for _, x := range xs {
		if mentions(name, x) {
			return true
		}
	}
	return false
}

func mentionsFields(name string, fs []*ast.FieldInit) bool {
	for _, f := range fs {
		if f.Value != nil && mentions(name, f.Value) {
			return true
		}
		if f.Value == nil && f.Name == name { // punning reads the local
			return true
		}
	}
	return false
}

// exprs maps e.expr over a list of rei expressions.
func (e *emitter) exprs(xs []ast.Expr) []goast.Expr {
	out := make([]goast.Expr, len(xs))
	for i, x := range xs {
		out[i] = e.expr(x)
	}
	return out
}

func (e *emitter) expr(x ast.Expr) goast.Expr {
	switch x := x.(type) {
	case *ast.Literal:
		return literalGo(x)
	case *ast.Ident:
		return ident(e.goIdent(x.Name))
	case *ast.Paren:
		return e.expr(x.X)
	case *ast.Ascription:
		return e.expr(x.X)
	case *ast.Binary:
		return binaryExpr(x.Op, e.expr(x.Left), e.expr(x.Right))
	case *ast.Unary:
		return unaryExpr(x.Op, e.expr(x.X))
	case *ast.Call:
		return e.callExpr(x)
	case *ast.FieldAccess:
		return sel(e.expr(x.Recv), exported(x.Name))
	case *ast.RecordLit:
		return e.recordLit(x)
	case *ast.RecordUpd:
		return e.recordUpd(x)
	case *ast.Constructor:
		return e.constructor(x)
	case *ast.MatchExpr:
		return e.matchExpr(x)
	case *ast.IfExpr:
		return e.ifExpr(x)
	case *ast.Pipe:
		return e.pipe(x)
	case *ast.MethodCall:
		return e.methodCall(x)
	case *ast.Closure:
		return e.closure(x)
	case *ast.TupleLit:
		return e.tupleLit(x)
	case *ast.TupleField:
		return sel(e.expr(x.Recv), "F"+strconv.Itoa(x.Index))
	case *ast.ListLit:
		return e.listLit(x)
	case *ast.Index:
		return &goast.IndexExpr{X: e.expr(x.Recv), Index: e.expr(x.Index)}
	case *ast.Block:
		return e.blockValue(x)
	default:
		return rawExpr("/* unsupported expr */")
	}
}

// recordLit emits `D[args]{ Field: v, … }` (DYNAMICS.md §3); type arguments come
// from the type the checker inferred for the literal.
func (e *emitter) recordLit(x *ast.RecordLit) goast.Expr {
	lit := &goast.CompositeLit{Type: instantiate(ident(x.Type.Name), e.typeArgsOf(x))}
	for _, fi := range x.Fields {
		val := e.fieldValue(fi)
		lit.Elts = append(lit.Elts, &goast.KeyValueExpr{Key: ident(exported(fi.Name)), Value: val})
	}
	return lit
}

// recordUpd emits a copy-and-override IIFE, since Go has no struct-update syntax.
func (e *emitter) recordUpd(x *ast.RecordUpd) goast.Expr {
	goT := e.goType(e.info.Types[x])
	stmts := []goast.Stmt{define(ident("__u"), e.expr(x.Base))}
	for _, fi := range x.Fields {
		stmts = append(stmts, &goast.AssignStmt{
			Lhs: []goast.Expr{sel(ident("__u"), exported(fi.Name))},
			Tok: gotoken.ASSIGN,
			Rhs: []goast.Expr{e.fieldValue(fi)},
		})
	}
	stmts = append(stmts, ret(ident("__u")))
	lit := &goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(goT)},
		Body: &goast.BlockStmt{List: stmts},
	}
	return call(lit)
}

// fieldValue is a record field's initializer, resolving the punning shorthand
// `{ name }` to the local `name`.
func (e *emitter) fieldValue(fi *ast.FieldInit) goast.Expr {
	if fi.Value != nil {
		return e.expr(fi.Value)
	}
	return ident(e.resolve(fi.Name))
}

// typeArgsOf renders the `[T, …]` instantiation for a record/constructor literal
// from the type the checker recorded, or nil when non-generic.
func (e *emitter) typeArgsOf(x ast.Expr) []goast.Expr {
	con, ok := types.Force(e.info.Types[x]).(*types.Con)
	if !ok || len(con.Args) == 0 {
		return nil
	}
	return e.goTypeArgs(con.Args)
}

// goIdent resolves a value reference to its Go identifier: a local binding (which
// shadows a function of the same name), else a function name, else the escaped
// name.
func (e *emitter) goIdent(name string) string {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		if g, ok := e.scopes[i][name]; ok {
			return g // a local binding shadows a function of the same name
		}
	}
	if _, ok := e.fns[name]; ok {
		return goFuncName(e.fns[name])
	}
	return goSafe(name)
}

func (e *emitter) callExpr(c *ast.Call) goast.Expr { return e.callParts(c.Fn, c.Args) }

// callParts emits an application of fn to args, used by both call and pipe.
func (e *emitter) callParts(fn ast.Expr, args []ast.Expr) goast.Expr {
	if id, ok := fn.(*ast.Ident); ok {
		if goCall, ok := e.builtinCall(id.Name, args); ok {
			return goCall
		}
	}
	return call(e.expr(fn), e.exprs(args)...)
}

// pipe emits the desugared application the checker recorded for `x |> f(ā)`.
func (e *emitter) pipe(p *ast.Pipe) goast.Expr {
	if eff, ok := e.info.Pipes[p]; ok {
		return e.expr(eff)
	}
	return e.callParts(p.Right, []ast.Expr{p.Left}) // fallback
}

// builtinCall maps the temporary M3 prelude built-ins to Go (replaced in M9).
func (e *emitter) builtinCall(name string, reiArgs []ast.Expr) (goast.Expr, bool) {
	switch name {
	case "print_int", "print_string":
		e.imports["fmt"] = true
		return call(qualified("fmt", "Println"), e.exprs(reiArgs)...), true
	}
	return nil, false
}

func isExprStmt(s ast.Stmt) bool {
	_, ok := s.(*ast.ExprStmt)
	return ok
}

// goFuncName maps a rei function to its Go name: `main` stays `main`; a `pub`
// function is exported (capitalized); a private one keeps its lower-case name.
func goFuncName(fn *ast.FnDecl) string {
	if fn.Name == "main" {
		return "main"
	}
	if fn.Pub {
		return exported(fn.Name)
	}
	return goSafe(fn.Name)
}

func exported(name string) string {
	if name == "" {
		return name
	}
	r := []rune(name)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// goType translates a rei type to Go (DYNAMICS.md §2), tracking which runtime
// types (Option/Result/TupleN) the program uses so the prelude can be emitted
// on demand.
func (e *emitter) goType(t types.Type) goast.Expr {
	switch t := types.Force(t).(type) {
	case *types.Con:
		switch t.Name {
		case "Int":
			return ident("int")
		case "Float":
			return ident("float64")
		case "String":
			return ident("string")
		case "Bool":
			return ident("bool")
		case "Byte":
			return ident("byte")
		case "Unit":
			return unitType()
		case "List":
			return &goast.ArrayType{Elt: e.goType(t.Args[0])}
		case "Map":
			return &goast.MapType{Key: e.goType(t.Args[0]), Value: e.goType(t.Args[1])}
		case "Option":
			e.usedOption = true
			return instantiate(ident("Option"), e.goTypeArgs(t.Args))
		case "Result":
			e.usedResult = true
			return instantiate(ident("Result"), e.goTypeArgs(t.Args))
		case "Error":
			return ident("error") // the prelude Error interface is Go's error (DYNAMICS.md §6)
		default:
			return e.foreignType(t.Name, e.goTypeArgs(t.Args)) // a "pkg.Type" from an imported rei module
		}
	case *types.Tuple:
		e.usedTuples[len(t.Elems)] = true
		return instantiate(ident(tupleName(len(t.Elems))), e.goTypeArgs(t.Elems))
	case *types.Ref:
		return &goast.StarExpr{X: e.goType(t.Elem)}
	case *types.Fn:
		params := &goast.FieldList{}
		for _, p := range t.Params {
			params.List = append(params.List, &goast.Field{Type: e.goType(p)})
		}
		ft := &goast.FuncType{Params: params}
		if !types.IsUnit(t.Result) {
			ft.Results = results(e.goType(t.Result))
		}
		return ft
	case *types.Var:
		return ident(exported(t.Name)) // Go type parameter (M6)
	default:
		return ident("any")
	}
}

// foreignType builds the Go type for a possibly module-qualified name like
// "geom.Shape" (a selector) or a local declared type (a bare identifier),
// applied to its type arguments.
func (e *emitter) foreignType(name string, args []goast.Expr) goast.Expr {
	if i := strings.IndexByte(name, '.'); i > 0 {
		e.noteForeign(name)
		return instantiate(qualified(name[:i], name[i+1:]), args)
	}
	return instantiate(ident(name), args)
}

// noteForeign registers the Go import for a qualified name like "geom.Shape"
// that refers to an imported rei module, so the package selector resolves. It is
// a no-op for unqualified (local) names.
func (e *emitter) noteForeign(qualified string) {
	if i := strings.IndexByte(qualified, '.'); i > 0 {
		if imp, ok := e.foreignImport[qualified[:i]]; ok {
			e.imports[imp] = true
		}
	}
}

// tupleName is the generated struct name for an n-ary tuple.
func tupleName(n int) string { return fmt.Sprintf("Tuple%d", n) }

// goTypeArgs renders a list of type arguments, or nil for none.
func (e *emitter) goTypeArgs(args []types.Type) []goast.Expr {
	if len(args) == 0 {
		return nil
	}
	out := make([]goast.Expr, len(args))
	for i, a := range args {
		out[i] = e.goType(a)
	}
	return out
}

// goTypeAST renders a surface type directly to Go, used for struct field types
// where the checker's resolved type is not threaded through.
func goTypeAST(t ast.Type) goast.Expr {
	switch t := t.(type) {
	case *ast.NamedType:
		if t.Module == "" && len(t.Args) == 0 {
			switch t.Name {
			case "Int":
				return ident("int")
			case "Float":
				return ident("float64")
			case "String":
				return ident("string")
			case "Bool":
				return ident("bool")
			case "Byte":
				return ident("byte")
			case "Unit":
				return unitType()
			}
		}
		switch t.Name {
		case "List":
			return &goast.ArrayType{Elt: goTypeAST(t.Args[0])}
		case "Map":
			return &goast.MapType{Key: goTypeAST(t.Args[0]), Value: goTypeAST(t.Args[1])}
		}
		args := make([]goast.Expr, len(t.Args))
		for i, a := range t.Args {
			args[i] = goTypeAST(a)
		}
		var base goast.Expr
		if t.Module != "" {
			base = qualified(t.Module, t.Name)
		} else {
			base = ident(t.Name)
		}
		return instantiate(base, args)
	case *ast.VarType:
		return ident(exported(t.Name))
	case *ast.RefType:
		return &goast.StarExpr{X: goTypeAST(t.Elem)}
	case *ast.FnType:
		params := &goast.FieldList{}
		for _, p := range t.Params {
			params.List = append(params.List, &goast.Field{Type: goTypeAST(p)})
		}
		return &goast.FuncType{Params: params, Results: results(goTypeAST(t.Result))}
	default:
		return ident("any")
	}
}

func literalGo(l *ast.Literal) goast.Expr {
	switch l.Kind {
	case token.TRUE:
		return ident("true")
	case token.FALSE:
		return ident("false")
	case token.INT:
		return &goast.BasicLit{Kind: gotoken.INT, Value: l.Lit}
	case token.FLOAT:
		return &goast.BasicLit{Kind: gotoken.FLOAT, Value: l.Lit}
	case token.STRING:
		return &goast.BasicLit{Kind: gotoken.STRING, Value: l.Lit}
	case token.BYTE:
		return &goast.BasicLit{Kind: gotoken.CHAR, Value: l.Lit}
	}
	if l.Lit == "()" {
		return unitLit()
	}
	return rawExpr(l.Lit) // int/float/string literals share Go's syntax for the M3 subset
}

// goKeywords are Go reserved words; a rei identifier colliding with one is
// suffixed with '_' so the output is valid Go.
var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
}

func goSafe(name string) string {
	if goKeywords[name] {
		return name + "_"
	}
	return name
}
