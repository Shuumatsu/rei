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
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"rei.dev/ffi"
	"rei.dev/sema"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// bodyCtx is the per-file generation context. It embeds the read-only *Package
// (the shared package symbol model) and the write-only *Usage (this file's runtime/
// import requirements), and carries the small per-body scratch — the fresh-name
// counters, the shadow-renaming scope stack, and the generic-method type-erasure
// set. State is thus split by lifecycle: read-only model, write-only requirements,
// transient scratch. Tail placement is not state — it is threaded as an explicit
// `placement` parameter through the statement emitters (placeValue/tailStmt/...).
type bodyCtx struct {
	*Package // read-only package symbol model (shared across files)
	*Usage   // write-only runtime/import requirements (per file, merged at assembly)

	curStem      string              // file (stem) whose decls are currently being emitted
	tmp          int                 // counter for generated temporaries
	scopes       []map[string]string // shadow-renaming scope stack (DYNAMICS.md §5)
	shadowN      int
	eraseTParams map[string]bool // method type params to render as `any` (generic-method Go method/interface entry)
}

func (e *bodyCtx) freshTmp() string {
	e.tmp++
	return fmt.Sprintf("__m%d", e.tmp)
}

// Emit produces gofmt-clean Go source for a checked module. The returned string
// is formatted; on a formatting failure the unformatted source is returned with
// the error so the caller can show what was generated. (file is retained for API
// compatibility; codegen no longer threads source positions into the output.)
func Emit(file string, m *ast.Module, info *sema.Info) (string, error) {
	return EmitFile(file, m, info, packageName(m))
}

// EmitFile lowers a single file as a one-file package with the given Go package
// name. A one-file package is its own root — its sole file plays the `package.rei`
// role — so its `pub` surface is the package's external API. (The multi-file facade
// rule, where a name is external only when `pub` in `package.rei`, lives in
// sema.packageInterface.) Stem "" suffices: one file has no sibling references and
// no cross-file name collisions.
func EmitFile(file string, m *ast.Module, info *sema.Info, pkgName string) (string, error) {
	external := map[string]bool{}
	for _, d := range m.Decls {
		if name, pub, ok := topLevelName(d); ok && pub {
			external["\x00"+name] = true
		}
	}
	return EmitPackage(file, map[string]*ast.Module{"": m}, []string{""}, info, pkgName, external)
}

// topLevelName returns a top-level declaration's name and `pub` flag (ok=false for
// forms that introduce no package-level Go identifier).
func topLevelName(d ast.Decl) (name string, pub bool, ok bool) {
	switch d := d.(type) {
	case *ast.FnDecl:
		return d.Name, d.Pub, true
	case *ast.TypeDecl:
		return d.Name, d.Pub, true
	}
	return "", false, false
}

// codegenError is a controlled codegen abort: a form codegen cannot lower. The
// spec promises a well-typed rei program emits Go that compiles (DESIGN §10), so
// rather than emit a placeholder comment that yields non-compiling Go (referencing
// unbound names), such a path panics with unsupportedErr, which EmitPackage
// recovers into the returned error. Most call sites are unreachable given sema and
// the match classifier; a few are genuine not-yet-supported forms (e.g.
// constructor patterns in `let`) that now fail cleanly instead of silently.
type codegenError struct{ msg string }

func (e codegenError) Error() string { return e.msg }

// unsupportedErr builds the abort value; callers `panic(unsupportedErr(...))` so
// Go sees a terminating statement (no spurious "missing return").
func unsupportedErr(format string, args ...any) codegenError {
	return codegenError{msg: "codegen: " + fmt.Sprintf(format, args...)}
}

func derives(td *ast.TypeDecl, cap string) bool {
	for _, d := range td.Derives {
		if d == cap {
			return true
		}
	}
	return false
}

// EmitPackage lowers a whole package — the `.rei` files of one directory, given as
// `files` keyed by stem in `order` — to one Go package named `pkgName` (the entry
// package stays `main`). `external` is sema's set of external `(file, name)` decls
// (keyed "stem\x00name"). Files are concatenated for the package model's
// package-global scans (buildPackage), but generated in `order`, each file against the shared
// read-only model so its declarations and same-file references resolve through the
// package-wide name table.
func EmitPackage(file string, files map[string]*ast.Module, order []string, info *sema.Info, pkgName string, external map[string]bool) (code string, err error) {
	// A codegen path that cannot lower its input panics with codegenError (via
	// unsupportedErr) instead of emitting a placeholder comment that produces
	// non-compiling Go; recover it here into a clear error. Any other panic is a
	// real bug and re-propagates.
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(codegenError); ok {
				code, err = "", ce
				return
			}
			panic(r)
		}
	}()
	combined := &ast.Module{}
	for _, stem := range order {
		if f := files[stem]; f != nil {
			combined.Imports = append(combined.Imports, f.Imports...)
			combined.Decls = append(combined.Decls, f.Decls...)
		}
	}
	// Build the read-only package symbol model once — the only genuinely
	// package-wide step: the name table plus each type's structure, which per-file
	// generation consults but never mutates.
	pkg := buildPackage(combined, info, external, order, files)

	// Generate each file independently against the shared model: a pure
	// (Package, file) -> (decls, Usage). The per-file requirements are merged so the
	// assembled prelude/imports cover the whole package.
	merged := newUsage()
	var decls []goast.Decl
	for _, stem := range order {
		f := files[stem]
		if f == nil {
			continue
		}
		fileDecls, used := generateFile(pkg, stem, f)
		decls = append(decls, fileDecls...)
		merged.merge(used)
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

	// The prelude the program actually uses. runtime() finalizes the merged Usage
	// (deriving transitive flags and adding the imports the prelude itself needs), so
	// it runs before the import block is built.
	runtime := merged.runtime(pkg)

	var out strings.Builder
	fmt.Fprintf(&out, "package %s\n\n", pkgName)
	if len(merged.imports) > 0 {
		imps := make([]string, 0, len(merged.imports))
		for imp := range merged.imports {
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

// generateFile lowers one file's declarations to Go against the shared, read-only
// package model — in isolation. It opens a fresh bodyCtx (its own fresh-name
// counters, scope stack, and Usage sink), so files never share per-body state, and
// returns the file's Go declarations plus the runtime requirements it accumulated.
func generateFile(pkg *Package, stem string, f *ast.Module) ([]goast.Decl, *Usage) {
	c := &bodyCtx{Package: pkg, Usage: newUsage(), curStem: stem}
	var decls []goast.Decl
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			decls = append(decls, c.typeDecl(d)...)
		case *ast.UsingDecl:
			if dd := c.usingDecl(d); dd != nil {
				decls = append(decls, dd)
			}
		case *ast.InterfaceDecl:
			decls = append(decls, c.interfaceDecl(d))
		case *ast.ImplDecl:
			decls = append(decls, c.implDecl(d)...)
		case *ast.FnDecl:
			decls = append(decls, c.fn(d))
		}
	}
	return decls, c.Usage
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
func (e *bodyCtx) typeDecl(td *ast.TypeDecl) []goast.Decl {
	var decls []goast.Decl
	switch body := td.Body.(type) {
	case *ast.RecordBody:
		fields := &goast.FieldList{}
		for _, f := range body.Fields {
			fields.List = append(fields.List, field(exported(f.Name), e.goTypeAST(f.Type)))
		}
		decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name:       ident(e.goTypeName(e.curStem, td.Name)),
			TypeParams: e.boundedTypeParams(td.Name, td.Params),
			Type:       &goast.StructType{Fields: fields},
		}}})
	case *ast.SumBody:
		decls = append(decls, e.adtDecl(td, body)...)
	}
	if len(td.Derives) > 0 {
		decls = append(decls, e.deriveMethods(td)...)
	}
	if derives(td, "Ord") {
		decls = append(decls, e.deriveOrd(td)...)
	}
	return decls
}

// deriveOrd emits the lexicographic comparator a `derive(Ord)` type uses for
// `<`/`>`/`<=`/`>=` (Go has no generic ordering, so a function is generated). It
// produces `reiCmp_T(a, b) int` returning negative / zero / positive, comparing
// variants by declaration order (a rank function) and then fields left-to-right;
// each field is compared with `cmp.Compare` (an ordered primitive or an Ord-bounded
// type parameter) or recursively with the field type's own `reiCmp_` (a nested
// Ord-deriving type). sema has already checked every field is Ord.
func (e *bodyCtx) deriveOrd(td *ast.TypeDecl) []goast.Decl {
	switch body := td.Body.(type) {
	case *ast.RecordBody:
		var fcs []fieldCmp
		for _, f := range body.Fields {
			fcs = append(fcs, fieldCmp{typ: f.Type, x: sel(ident("a"), exported(f.Name)), y: sel(ident("b"), exported(f.Name))})
		}
		return []goast.Decl{e.cmpFnDecl(td, ordCmpName(e.goTypeName(e.curStem, td.Name)), e.cmpFields(fcs))}
	case *ast.SumBody:
		return e.deriveOrdADT(td, body)
	}
	return nil
}

// cmpFnDecl builds a `func reiCmp_T[params](a, b T) int` shell with the given body.
func (e *bodyCtx) cmpFnDecl(td *ast.TypeDecl, name string, body []goast.Stmt) *goast.FuncDecl {
	tn := e.goTypeName(e.curStem, td.Name)
	selfT := func() goast.Expr { return instantiate(ident(tn), typeParamArgs(td.Params)) }
	return &goast.FuncDecl{
		Name: ident(name),
		Type: &goast.FuncType{
			TypeParams: e.boundedTypeParams(td.Name, td.Params),
			Params:     &goast.FieldList{List: []*goast.Field{field("a", selfT()), field("b", selfT())}},
			Results:    results(ident("int")),
		},
		Body: &goast.BlockStmt{List: body},
	}
}

// deriveOrdADT emits a sum type's comparator plus its rank function (variant index
// by declaration order). The comparator orders by rank first, then field-wise
// within the same variant.
func (e *bodyCtx) deriveOrdADT(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	params := td.Params
	tn := e.goTypeName(e.curStem, td.Name)
	variantT := func(v *ast.Variant) goast.Expr { return instantiate(ident(tn+v.Name), typeParamArgs(params)) }

	// reiRank_T(s) int — the variant's declaration index.
	rankSwitch := &goast.TypeSwitchStmt{Assign: &goast.ExprStmt{X: &goast.TypeAssertExpr{X: ident("s")}}, Body: &goast.BlockStmt{}}
	for i, v := range sum.Variants {
		rankSwitch.Body.List = append(rankSwitch.Body.List, &goast.CaseClause{
			List: []goast.Expr{variantT(v)}, Body: []goast.Stmt{ret(intLit(i))},
		})
	}
	rankFn := &goast.FuncDecl{
		Name: ident(ordRankName(tn)),
		Type: &goast.FuncType{
			TypeParams: e.boundedTypeParams(td.Name, params),
			Params:     &goast.FieldList{List: []*goast.Field{field("s", instantiate(ident(tn), typeParamArgs(params)))}},
			Results:    results(ident("int")),
		},
		Body: &goast.BlockStmt{List: []goast.Stmt{rankSwitch, ret(intLit(0))}},
	}

	// reiCmp_T(a, b) int — rank first, then fields within the matched variant.
	e.imports["cmp"] = true
	rankCall := func(arg goast.Expr) goast.Expr {
		return call(instantiate(ident(ordRankName(tn)), typeParamArgs(params)), arg)
	}
	body := []goast.Stmt{&goast.IfStmt{
		Init: &goast.AssignStmt{Lhs: []goast.Expr{ident("__ra"), ident("__rb")}, Tok: gotoken.DEFINE, Rhs: []goast.Expr{rankCall(ident("a")), rankCall(ident("b"))}},
		Cond: binaryExpr(token.NEQ, ident("__ra"), ident("__rb")),
		Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(qualified("cmp", "Compare"), ident("__ra"), ident("__rb")))}},
	}}
	if anyVariantHasFields(sum) {
		sw := &goast.TypeSwitchStmt{Assign: define(ident("x"), &goast.TypeAssertExpr{X: ident("a")}), Body: &goast.BlockStmt{}}
		for _, v := range sum.Variants {
			var caseBody []goast.Stmt
			if len(v.Fields) == 0 {
				caseBody = []goast.Stmt{ret(intLit(0))} // same rank, no fields ⇒ equal
			} else {
				caseBody = append(caseBody, define(ident("y"), &goast.TypeAssertExpr{X: ident("b"), Type: variantT(v)}))
				var fcs []fieldCmp
				for i, f := range v.Fields {
					fname := variantFieldName(f, i)
					fcs = append(fcs, fieldCmp{typ: f.Type, x: sel(ident("x"), fname), y: sel(ident("y"), fname)})
				}
				caseBody = append(caseBody, e.cmpFields(fcs)...)
			}
			sw.Body.List = append(sw.Body.List, &goast.CaseClause{List: []goast.Expr{variantT(v)}, Body: caseBody})
		}
		body = append(body, sw)
	}
	body = append(body, ret(intLit(0)))
	return []goast.Decl{rankFn, e.cmpFnDecl(td, ordCmpName(tn), body)}
}

func anyVariantHasFields(sum *ast.SumBody) bool {
	for _, v := range sum.Variants {
		if len(v.Fields) > 0 {
			return true
		}
	}
	return false
}

// ordCmpName / ordRankName are the generated comparator and rank functions for a
// derive(Ord) type.
func ordCmpName(name string) string  { return "reiCmp_" + strings.ReplaceAll(name, ".", "_") }
func ordRankName(name string) string { return "reiRank_" + strings.ReplaceAll(name, ".", "_") }

func intLit(n int) goast.Expr { return &goast.BasicLit{Kind: gotoken.INT, Value: strconv.Itoa(n)} }

// fieldCmp is one field comparison: the field's source type and the two operands.
type fieldCmp struct {
	typ  ast.Type
	x, y goast.Expr
}

// cmpFields lowers a lexicographic comparison of an ordered field list to Go: every
// field but the last is `if __c := cmp(x,y); __c != 0 { return __c }`, the last is
// `return cmp(x,y)`; an empty list returns 0.
func (e *bodyCtx) cmpFields(fields []fieldCmp) []goast.Stmt {
	if len(fields) == 0 {
		return []goast.Stmt{ret(intLit(0))}
	}
	var out []goast.Stmt
	for i, f := range fields {
		cmp := e.cmpFieldExpr(f.typ, f.x, f.y)
		if i == len(fields)-1 {
			out = append(out, ret(cmp))
			break
		}
		out = append(out, &goast.IfStmt{
			Init: define(ident("__c"), cmp),
			Cond: binaryExpr(token.NEQ, ident("__c"), intLit(0)),
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(ident("__c"))}},
		})
	}
	return out
}

// cmpFieldExpr compares one field to an `int`: a nested Ord-deriving type via its
// own comparator (recursively), otherwise via cmp.Compare (an ordered primitive or
// an Ord-bounded type parameter). sema guarantees the field type is Ord, so these
// are the only shapes that reach here.
func (e *bodyCtx) cmpFieldExpr(t ast.Type, x, y goast.Expr) goast.Expr {
	if nt, ok := t.(*ast.NamedType); ok && nt.Module == "" && (e.isADTName(nt.Name) || e.info.Records[nt.Name]) {
		args := make([]goast.Expr, len(nt.Args))
		for i, a := range nt.Args {
			args[i] = e.goTypeAST(a)
		}
		return call(instantiate(ident(ordCmpName(e.goTypeName(e.curStem, nt.Name))), args), x, y)
	}
	e.imports["cmp"] = true
	return call(qualified("cmp", "Compare"), binaryOperand(x), binaryOperand(y))
}

// usingDecl emits a transparent type alias `using Name<ā> = T` as a Go type alias
// `type Name[Ā any] = T` (the `=` form, so Name and T are identical in Go too;
// generic aliases require Go 1.24+). The checker has already substituted the alias
// away in value positions; this keeps the name available where the surface type
// is printed.
func (e *bodyCtx) usingDecl(u *ast.UsingDecl) goast.Decl {
	if u.Value != nil {
		// A value re-export `using f = path::item` lowers to a Go variable holding the
		// re-exported function value: `var F = item`. F's name comes from the
		// package-wide table (exported when external); the target resolves to its Go
		// name (a sibling function is bare; an imported one is package-qualified).
		name := u.Name
		if g, ok := e.topName(e.curStem, u.Name); ok {
			name = g
		}
		return &goast.GenDecl{Tok: gotoken.VAR, Specs: []goast.Spec{&goast.ValueSpec{
			Names:  []*goast.Ident{ident(name)},
			Values: []goast.Expr{e.reexportTarget(u.Value)},
		}}}
	}
	// A `pub using T = sib::T` alias to a SAME-PACKAGE sibling type promotes the
	// underlying declaration to its exported Go name (MODULES.md §9): the sibling's
	// own type decl already emits the Go type, so emit nothing here — a `type T = T`
	// would be self-recursive. (A cross-package target still emits a Go alias below.)
	if nt, ok := u.Type.(*ast.NamedType); ok && len(u.Params) == 0 && len(nt.Args) == 0 && nt.Module != "" {
		if mod := e.info.ReiModules[nt.Module]; mod != nil && mod.SamePackage {
			underlying := e.goTypeName(nt.Module, nt.Name)
			ext := u.Name
			if g, ok := e.topName(e.curStem, u.Name); ok {
				ext = g
			}
			if ext == underlying {
				return nil // promotion: the names coincide, no Go decl needed
			}
			return &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
				Name: ident(ext), Assign: 1, Type: ident(underlying),
			}}}
		}
	}
	return &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(u.Name),
		TypeParams: typeParamClause(u.Params),
		Assign:     1, // non-zero Pos selects the `type X = T` alias form
		Type:       e.goTypeAST(u.Type),
	}}}
}

// reexportTarget resolves a value re-export's target to the Go expression naming the
// re-exported function: a sibling function is a bare identifier (same Go package); an
// imported one is `pkg.Name` (with its import noted); a local one routes through the
// usual identifier path. Mirrors the sibling/cross-package split in methodCall.
func (e *bodyCtx) reexportTarget(v ast.Expr) goast.Expr {
	if fa, ok := v.(*ast.FieldAccess); ok {
		if id, ok := fa.Recv.(*ast.Ident); ok {
			if mod := e.info.ReiModules[id.Name]; mod != nil {
				if mod.SamePackage {
					if g, ok := e.topName(id.Name, fa.Name); ok {
						return ident(g)
					}
					return ident(exported(fa.Name))
				}
				e.imports[mod.GoImportPath] = true
				return qualified(mod.GoPkgName, exported(fa.Name))
			}
		}
	}
	return e.expr(v) // a local identifier (or any other form) routes through goIdent
}

// interfaceDecl emits a Go interface; a rei `fn m(self,…) -> r` becomes the Go
// method `M(…) r` (the self receiver is implicit in Go interfaces).
func (e *bodyCtx) interfaceDecl(id *ast.InterfaceDecl) goast.Decl {
	methods := &goast.FieldList{}
	for _, emb := range id.Embeds {
		methods.List = append(methods.List, &goast.Field{Type: e.goTypeAST(emb)}) // Go interface embedding
	}
	for _, ms := range id.Methods {
		params := &goast.FieldList{}
		for _, p := range ms.Params {
			params.List = append(params.List, &goast.Field{Type: e.goTypeAST(p.Type)})
		}
		ft := &goast.FuncType{Params: params}
		if !isUnitType(ms.Result) {
			ft.Results = results(e.goTypeAST(ms.Result))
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
func (e *bodyCtx) implDecl(id *ast.ImplDecl) []goast.Decl {
	owner := id.Type.Name
	if e.isADTName(owner) {
		return e.implDeclADT(id, owner)
	}
	params := e.typeParamNames[e.typeKey(owner)]
	var decls []goast.Decl
	for _, m := range id.Methods {
		if m.Recv == ast.RecvNone {
			decls = append(decls, e.assocFnDecl(owner, m))
			continue
		}
		selfType := recvType(m.Recv, e.goTypeName(e.curStem, owner), params)
		// A generic method's body lives in a shared free function carrying the
		// method's own type parameters (the receiver supplies the owner's); the Go
		// method delegates to it with those parameters erased to `any`, since a Go
		// method cannot declare type parameters. Calls lower to the shared function
		// directly (see methodCall), so the erased method is a method-set entry only.
		if mtps := e.methodTParams(owner, m); len(mtps) > 0 {
			decls = append(decls, e.sharedMethodFn(owner, m, selfType, mtps))
			decls = append(decls, e.delegatingMethod(owner, m, selfType, typeParamArgs(params), mtps))
			continue
		}
		e.pushScope()
		e.declare("self")
		for _, p := range m.Params {
			e.declare(p.Name)
		}
		fd := &goast.FuncDecl{
			Recv: &goast.FieldList{List: []*goast.Field{field("self", selfType)}},
			Name: ident(exported(m.Name)),
			Type: &goast.FuncType{Params: e.methodParams(m)},
			Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result, placement{})},
		}
		if !isUnitType(m.Result) {
			fd.Type.Results = results(e.goTypeAST(m.Result))
		}
		decls = append(decls, fd)
		e.popScope()
	}
	return decls
}

func (e *bodyCtx) implDeclADT(id *ast.ImplDecl, owner string) []goast.Decl {
	params := e.typeParamNames[e.typeKey(owner)]
	var decls []goast.Decl
	for _, m := range id.Methods {
		if m.Recv == ast.RecvNone {
			decls = append(decls, e.assocFnDecl(owner, m))
			continue
		}
		mtps := e.methodTParams(owner, m)
		ownerGo := e.goTypeName(e.curStem, owner)
		// Shared body: self is the ADT interface value (already a reference).
		selfType := instantiate(ident(ownerGo), typeParamArgs(params))
		decls = append(decls, e.sharedMethodFn(owner, m, selfType, mtps))
		// Per-variant delegating methods (declaration order).
		for _, v := range e.ownerVariants(owner) {
			recv := instantiate(ident(ownerGo+v.Name), typeParamArgs(params))
			decls = append(decls, e.delegatingMethod(owner, m, recv, typeParamArgs(params), mtps))
		}
	}
	return decls
}

// sharedMethodName is the free function a method's body lowers to: the receiver
// becomes its zeroth argument (DYNAMICS.md §3). The owner's Go name comes from the
// package-wide table (file-qualified on collision), so the generated function name
// matches between the method declaration and every call site.
func (e *bodyCtx) sharedMethodName(owner, method string) string {
	return "reimethod_" + e.goTypeName(e.curStem, owner) + "_" + method
}

// assocFnName is the free function an associated function (an impl method with no
// receiver) lowers to.
func (e *bodyCtx) assocFnName(owner, fn string) string {
	return "reiassoc_" + e.goTypeName(e.curStem, owner) + "_" + fn
}

// assocFnDecl emits an associated function (no receiver) as a namespaced free
// function carrying the owner's type parameters (with bounds) plus its own. A call
// `Owner.f(ā)` lowers to a call on this function (methodCall).
func (e *bodyCtx) assocFnDecl(owner string, m *ast.Method) *goast.FuncDecl {
	e.pushScope()
	for _, p := range m.Params {
		e.declare(p.Name)
	}
	fd := &goast.FuncDecl{
		Name: ident(e.assocFnName(owner, m.Name)),
		Type: &goast.FuncType{TypeParams: e.sharedFnTypeParams(owner, e.methodTParams(owner, m)), Params: e.methodParams(m)},
		Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result, placement{})},
	}
	if !isUnitType(m.Result) {
		fd.Type.Results = results(e.goTypeAST(m.Result))
	}
	e.popScope()
	return fd
}

// sharedMethodFn emits the free function holding a method's body. Its type
// parameters are the owner's (carrying their bounds) followed by the method's own
// (a generic method — unbounded `any`); the body sees the real type parameters, so
// nothing is erased here.
func (e *bodyCtx) sharedMethodFn(owner string, m *ast.Method, selfType goast.Expr, mtps []string) *goast.FuncDecl {
	e.pushScope()
	e.declare("self")
	for _, p := range m.Params {
		e.declare(p.Name)
	}
	params := &goast.FieldList{List: []*goast.Field{field("self", selfType)}}
	params.List = append(params.List, e.methodParams(m).List...)
	fd := &goast.FuncDecl{
		Name: ident(e.sharedMethodName(owner, m.Name)),
		Type: &goast.FuncType{TypeParams: e.sharedFnTypeParams(owner, mtps), Params: params},
		Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result, placement{})},
	}
	if !isUnitType(m.Result) {
		fd.Type.Results = results(e.goTypeAST(m.Result))
	}
	e.popScope()
	return fd
}

// delegatingMethod emits the thin Go method that forwards to the shared free
// function. A generic method's own type parameters are erased to `any` here (the
// receiver cannot carry them); the shared function is instantiated at the owner's
// type arguments followed by `any` for each erased parameter.
func (e *bodyCtx) delegatingMethod(owner string, m *ast.Method, recv goast.Expr, ownerArgs []goast.Expr, mtps []string) *goast.FuncDecl {
	sharedArgs := append([]goast.Expr{}, ownerArgs...)
	for range mtps {
		sharedArgs = append(sharedArgs, ident("any"))
	}
	callArgs := []goast.Expr{ident("self")}
	for _, p := range m.Params {
		callArgs = append(callArgs, ident(goSafe(p.Name)))
	}
	callExpr := call(instantiate(ident(e.sharedMethodName(owner, m.Name)), sharedArgs), callArgs...)
	var stmt goast.Stmt
	if isUnitType(m.Result) {
		stmt = &goast.ExprStmt{X: callExpr}
	} else {
		stmt = ret(callExpr)
	}
	e.eraseTParams = setOf(mtps)
	defer func() { e.eraseTParams = nil }()
	fd := &goast.FuncDecl{
		Recv: &goast.FieldList{List: []*goast.Field{field("self", recv)}},
		Name: ident(exported(m.Name)),
		Type: &goast.FuncType{Params: e.methodParams(m)},
		Body: &goast.BlockStmt{List: []goast.Stmt{stmt}},
	}
	if !isUnitType(m.Result) {
		fd.Type.Results = results(e.goTypeAST(m.Result))
	}
	return fd
}

// sharedFnTypeParams renders a shared method function's Go type-parameter clause:
// the owner's parameters (with their declared bounds) followed by the method's own
// (a generic method), each constrained by `any`.
func (e *bodyCtx) sharedFnTypeParams(owner string, mtps []string) *goast.FieldList {
	fl := e.boundedTypeParams(owner, e.typeParamNames[e.typeKey(owner)])
	if len(mtps) == 0 {
		return fl
	}
	if fl == nil {
		fl = &goast.FieldList{}
	}
	for _, p := range mtps {
		fl.List = append(fl.List, field(exported(p), ident("any")))
	}
	return fl
}

// methodTParams returns a method's own type parameters: the type variables in its
// signature that are not the owner's, in first-occurrence order (mirrors sema's
// methodTypeParams). They are the parameters the shared free function carries and
// the Go method erases to `any`.
func (e *bodyCtx) methodTParams(owner string, m *ast.Method) []string {
	ownerSet := map[string]bool{}
	for _, p := range e.typeParamNames[e.typeKey(owner)] {
		ownerSet[p] = true
	}
	var names []string
	seen := map[string]bool{}
	var walk func(t ast.Type)
	walk = func(t ast.Type) {
		switch t := t.(type) {
		case *ast.VarType:
			if !ownerSet[t.Name] && !seen[t.Name] {
				seen[t.Name] = true
				names = append(names, t.Name)
			}
		case *ast.NamedType:
			for _, a := range t.Args {
				walk(a)
			}
		case *ast.RefType:
			walk(t.Elem)
		case *ast.FnType:
			for _, p := range t.Params {
				walk(p)
			}
			walk(t.Result)
		case *ast.TupleType:
			for _, el := range t.Elems {
				walk(el)
			}
		}
	}
	for _, p := range m.Params {
		walk(p.Type)
	}
	walk(m.Result)
	return names
}

func setOf(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// methodParams renders a method's explicit parameters (the self receiver is
// emitted separately). Names use goSafe directly since each method opens a fresh
// scope, so the first binding of a name is never renamed.
func (e *bodyCtx) methodParams(m *ast.Method) *goast.FieldList {
	fl := &goast.FieldList{}
	for _, p := range m.Params {
		fl.List = append(fl.List, field(goSafe(p.Name), e.goTypeAST(p.Type)))
	}
	return fl
}

// methodSigField renders a method's signature as a Go interface-method field
// (name plus parameter and result types, no receiver). The signature matches the
// method emitted on the concrete type, so the type satisfies the interface
// structurally. Used to list an ADT's own methods in its sealed interface. A
// generic method's own type parameters are erased to `any`, matching the Go method.
func (e *bodyCtx) methodSigField(owner string, m *ast.Method) *goast.Field {
	e.eraseTParams = setOf(e.methodTParams(owner, m))
	defer func() { e.eraseTParams = nil }()
	params := &goast.FieldList{}
	for _, p := range m.Params {
		params.List = append(params.List, &goast.Field{Type: e.goTypeAST(p.Type)})
	}
	ft := &goast.FuncType{Params: params}
	if !isUnitType(m.Result) {
		ft.Results = results(e.goTypeAST(m.Result))
	}
	return field(exported(m.Name), ft)
}

// ownerVariants returns an ADT's variants in declaration order.
func (e *bodyCtx) ownerVariants(owner string) []*ast.Variant {
	return e.adtVariants[e.typeKey(owner)]
}

func (e *bodyCtx) isADTName(name string) bool {
	key := e.typeKey(name)
	for k := range e.variants {
		if strings.HasPrefix(k, key+".") {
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
func (e *bodyCtx) blockAST(b *ast.Block, result ast.Type, place placement) []goast.Stmt {
	last := len(b.Stmts) - 1
	hasValue := b.HasValue
	var out []goast.Stmt
	for i, s := range b.Stmts {
		if i == last && hasValue {
			// The tail goes through tailStmt so a match/if/block body lowers straight
			// into the method's `return` rather than an IIFE (REVIEW.md codegen L5).
			// The return-vs-bare decision is driven by the *surface* result type
			// (always present), not the tail expression's checked type, which may be
			// absent for a cross-module value (e.g. a foreign record literal).
			out = append(out, e.tailStmtForResult(s.(*ast.ExprStmt).X, result, place)...)
			continue
		}
		out = append(out, e.stmt(s, b.Stmts[i+1:])...)
	}
	return out
}

// tailStmtForResult emits a method/function tail when the result is known only as
// a surface type. A Unit result emits a bare statement; otherwise the value is
// returned (or, for an inlined match/if/block, lowered into the return). The
// tail's checked type — used by control-flow lowering for the nested goType — is
// looked up when present.
func (e *bodyCtx) tailStmtForResult(x ast.Expr, result ast.Type, place placement) []goast.Stmt {
	if isUnitType(result) {
		return e.tailStmt(x, nil, place)
	}
	if t := e.info.Types[x]; t != nil {
		return e.tailStmt(x, t, place)
	}
	// Non-Unit result with no checked type: it is a value, so return it directly.
	// (A bare match/if/block here would have a checked type; this path is reached
	// only by plain value expressions such as a cross-module record literal.)
	return []goast.Stmt{placeValue(place, e.expr(x))}
}

func isUnitType(t ast.Type) bool {
	n, ok := t.(*ast.NamedType)
	return ok && n.Module == "" && len(n.Args) == 0 && n.Name == "Unit"
}

// deriveMethods emits Go methods for a type's derive(...) clause. Show, Eq, and
// Clone need generated bodies; Comparable/Hash are satisfied by Go's native
// comparability and only contribute capabilities (handled in the checker), so they
// need no method here. Ord generates a comparator function separately (deriveOrd),
// since a user type is not natively ordered in Go.
func (e *bodyCtx) deriveMethods(td *ast.TypeDecl) []goast.Decl {
	// An ADT is a Go interface, which cannot be a method receiver — the derived
	// methods live on each variant struct instead (the param/result types that
	// name the owner use the ADT interface).
	if sum, ok := td.Body.(*ast.SumBody); ok {
		return e.deriveMethodsADT(td, sum)
	}
	tn := e.goTypeName(e.curStem, td.Name)
	recv := func() *goast.FieldList {
		return &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(tn), typeParamArgs(td.Params)))}}
	}
	recvT := func() goast.Expr { return instantiate(ident(tn), typeParamArgs(td.Params)) }
	var decls []goast.Decl
	for _, d := range td.Derives {
		switch d {
		case "Show":
			// Delegate to the shared reiShow renderer so derive(Show) and
			// debug.print render identically in rei surface syntax (M1).
			e.usedShow = true
			decls = append(decls, &goast.FuncDecl{
				Recv: recv(), Name: ident("Show"),
				Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(ident("string"))},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(ident("reiShow"), ident("self")))}},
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

// deriveMethodsADT emits a sum type's derived methods on each variant struct
// (an ADT is a Go interface, so it cannot be the receiver). Param/result types
// that name the owner use the ADT interface, so the signatures are uniform
// across variants and match the interface's method set.
func (e *bodyCtx) deriveMethodsADT(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	tn := e.goTypeName(e.curStem, td.Name)
	ifaceT := func() goast.Expr { return instantiate(ident(tn), typeParamArgs(td.Params)) }
	recvOf := func(structName string) *goast.FieldList {
		return &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(structName), typeParamArgs(td.Params)))}}
	}
	var decls []goast.Decl
	for _, d := range td.Derives {
		for _, v := range sum.Variants {
			structName := tn + v.Name
			switch d {
			case "Show":
				// Delegate to the shared reiShow renderer so derive(Show) and
				// debug.print render identically in rei surface syntax (M1).
				e.usedShow = true
				decls = append(decls, &goast.FuncDecl{
					Recv: recvOf(structName), Name: ident("Show"),
					Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(ident("string"))},
					Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(ident("reiShow"), ident("self")))}},
				})
			case "Eq":
				e.imports["reflect"] = true
				decls = append(decls, &goast.FuncDecl{
					Recv: recvOf(structName), Name: ident("Eq"),
					Type: &goast.FuncType{Params: &goast.FieldList{List: []*goast.Field{field("o", ifaceT())}}, Results: results(ident("bool"))},
					Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(qualified("reflect", "DeepEqual"), ident("self"), ident("o")))}},
				})
			case "Clone":
				decls = append(decls, &goast.FuncDecl{
					Recv: recvOf(structName), Name: ident("Clone"),
					Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(ifaceT())},
					Body: &goast.BlockStmt{List: []goast.Stmt{ret(ident("self"))}},
				})
			}
		}
	}
	return decls
}

// methodCall emits `recv.M(args)`; Go auto-addresses an addressable receiver for
// pointer-receiver methods, so the auto-&/&mut of STATICS.md §10 needs no
// explicit wrapping here.
func (e *bodyCtx) methodCall(x *ast.MethodCall) goast.Expr {
	// `Type.fn(ā)` — a bare-type-name receiver — is a static call. A method called
	// this way is uniform function call (`Owner.m(recv, ā)` ≡ `recv.m(ā)`); an
	// associated function lowers to its namespaced free function.
	if con, ok := x.Recv.(*ast.Constructor); ok && con.Con.Type == nil && !con.Con.Leading &&
		len(con.Args) == 0 && len(con.Fields) == 0 &&
		(e.isADTName(con.Con.Name) || e.info.Records[con.Con.Name]) {
		owner := con.Con.Name
		if m := e.lookupMethodDecl(owner, x.Name); m != nil && m.Recv != ast.RecvNone {
			return e.ufcsCall(owner, m, x)
		}
		fn := goast.Expr(ident(e.assocFnName(owner, x.Name)))
		if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
			fn = instantiate(fn, e.goTypeArgs(targs))
		}
		return call(fn, e.exprs(x.Args)...)
	}
	if id, ok := x.Recv.(*ast.Ident); ok {
		if id.Name == "debug" {
			return e.debugCall(x)
		}
		if isPreludeModuleName(id.Name) {
			return e.moduleCall(id.Name, x)
		}
		if mod := e.info.ReiModules[id.Name]; mod != nil {
			// Explicit Go type arguments where Go cannot infer a type parameter that
			// occurs only inside an interface-typed (ADT) argument — e.g.
			// `list.Reverse[int](xs)`. Recorded in CallTypeArgs by synthReiModuleCall.
			withTArgs := func(fn goast.Expr) goast.Expr {
				if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
					return instantiate(fn, e.goTypeArgs(targs))
				}
				return fn
			}
			if mod.SamePackage {
				// `stem::fn` — a sibling file's function (id.Name is its stem); resolve
				// through the package-wide table so a file-qualified name is used.
				if g, ok := e.topName(id.Name, x.Name); ok {
					return call(withTArgs(ident(g)), e.exprs(x.Args)...)
				}
				return call(withTArgs(ident(exported(x.Name))), e.exprs(x.Args)...) // sibling: same-package call
			}
			e.imports[mod.GoImportPath] = true
			return call(withTArgs(qualified(mod.GoPkgName, exported(x.Name))), e.exprs(x.Args)...)
		}
		if pkg := e.info.FFI[id.Name]; pkg != nil {
			return e.ffiCall(pkg, x)
		}
	}
	// A generic method call lowers to its shared free function with explicit type
	// arguments, the receiver as the zeroth argument (DYNAMICS.md §3). Go cannot
	// infer a type parameter that occurs only inside the interface-typed receiver,
	// so they are supplied; the call stays fully typed even though the Go method
	// itself is `any`-erased. (CallTypeArgs is recorded only for a generic method.)
	if targs, ok := e.info.CallTypeArgs[x]; ok && len(targs) > 0 && allResolved(targs) {
		if owner := e.methodOwnerName(x.Recv); owner != "" {
			recv := e.expr(x.Recv)
			if m := e.lookupMethodDecl(owner, x.Name); m != nil {
				wantPtr := !e.isADTName(owner) && (m.Recv == ast.RecvRef || m.Recv == ast.RecvRefMut)
				recv = e.adaptReceiver(x.Recv, recv, wantPtr)
			}
			callArgs := append([]goast.Expr{recv}, e.exprs(x.Args)...)
			return call(instantiate(ident(e.sharedMethodName(owner, x.Name)), e.goTypeArgs(targs)), callArgs...)
		}
	}
	// A method on an imported Go value: emit recv.GoName(args) with the same
	// boundary marshaling as a foreign function result.
	if m := e.foreignMethod(x); m != nil {
		// A variadic method's trailing args go directly into the native Go call
		// (DYNAMICS.md §6) — same call-site form as a foreign function.
		goCall := call(sel(e.expr(x.Recv), m.GoName), e.exprs(x.Args)...)
		return e.marshalResult(goCall, types.Force(e.info.Types[x]))
	}
	return call(sel(e.expr(x.Recv), exported(x.Name)), e.exprs(x.Args)...)
}

// ufcsCall lowers a static method call `Owner.m(recv, args)` — uniform function
// call, where the first argument is the receiver, so it is exactly `recv.m(args)`.
// A generic method goes through the shared free function (its Go method is
// `any`-erased); any other method is the ordinary Go method call, where Go
// auto-addresses a pointer receiver.
func (e *bodyCtx) ufcsCall(owner string, m *ast.Method, x *ast.MethodCall) goast.Expr {
	recvExpr := x.Args[0]
	rest := e.exprs(x.Args[1:])
	if mtps := e.methodTParams(owner, m); len(mtps) > 0 {
		wantPtr := !e.isADTName(owner) && (m.Recv == ast.RecvRef || m.Recv == ast.RecvRefMut)
		recv := e.adaptReceiver(recvExpr, e.expr(recvExpr), wantPtr)
		fn := goast.Expr(ident(e.sharedMethodName(owner, x.Name)))
		if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
			fn = instantiate(fn, e.goTypeArgs(targs))
		}
		return call(fn, append([]goast.Expr{recv}, rest...)...)
	}
	return call(sel(e.expr(recvExpr), exported(x.Name)), rest...)
}

// staticMemberValue materializes `Owner.member` as a first-class function value
// (form A — the receiver is the first parameter). It is an η-expansion: a closure
// over the member's parameters that forwards to the underlying call. The closure's
// signature is the member's form-A function type (sema-recorded), so a method's
// receiver appears at its declared reference-ness. A method forwards to the Go
// method (or the shared free function when generic); an associated function to its
// namespaced free function.
func (e *bodyCtx) staticMemberValue(owner string, x *ast.FieldAccess) goast.Expr {
	ft, ok := types.Force(e.info.Types[x]).(*types.Fn)
	if !ok {
		return ident(e.goIdent(x.Name)) // defensive: not a function type (already an error)
	}
	params := &goast.FieldList{}
	args := make([]goast.Expr, len(ft.Params))
	for i, pt := range ft.Params {
		name := fmt.Sprintf("__a%d", i)
		params.List = append(params.List, field(name, e.goType(pt)))
		args[i] = ident(name)
	}
	fnType := &goast.FuncType{Params: params}
	if !types.IsUnit(ft.Result) {
		fnType.Results = results(e.goType(ft.Result))
	}
	body := e.staticMemberBody(owner, x, ft, args)
	var stmt goast.Stmt = &goast.ExprStmt{X: body}
	if !types.IsUnit(ft.Result) {
		stmt = ret(body)
	}
	return &goast.FuncLit{Type: fnType, Body: &goast.BlockStmt{List: []goast.Stmt{stmt}}}
}

// staticMemberBody builds the forwarding call inside a static member's η-expansion.
func (e *bodyCtx) staticMemberBody(owner string, x *ast.FieldAccess, ft *types.Fn, args []goast.Expr) goast.Expr {
	m := e.lookupMethodDecl(owner, x.Name)
	if m == nil || m.Recv == ast.RecvNone {
		// associated function → its namespaced free function (instantiated if generic)
		fn := goast.Expr(ident(e.assocFnName(owner, x.Name)))
		if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
			fn = instantiate(fn, e.goTypeArgs(targs))
		}
		return call(fn, args...)
	}
	recv, rest := args[0], args[1:]
	if mtps := e.methodTParams(owner, m); len(mtps) > 0 {
		// generic method → shared free function; adapt the receiver to its self type
		// (the shared function takes a record's &self/&mut self self by pointer).
		if !e.isADTName(owner) && (m.Recv == ast.RecvRef || m.Recv == ast.RecvRefMut) {
			if _, isRef := types.Force(ft.Params[0]).(*types.Ref); !isRef {
				recv = &goast.UnaryExpr{Op: gotoken.AND, X: recv}
			}
		}
		fn := goast.Expr(ident(e.sharedMethodName(owner, x.Name)))
		if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
			fn = instantiate(fn, e.goTypeArgs(targs))
		}
		return call(fn, append([]goast.Expr{recv}, rest...)...)
	}
	// ordinary method → the Go method call; Go auto-addresses the receiver param.
	return call(sel(recv, exported(x.Name)), rest...)
}

// methodOwnerName is the declared type name of a method call's receiver (looking
// through a reference), or "" if the receiver is not a record/ADT value.
func (e *bodyCtx) methodOwnerName(recv ast.Expr) string {
	rt := types.Force(e.info.Types[recv])
	if ref, ok := rt.(*types.Ref); ok {
		rt = types.Force(ref.Elem)
	}
	if con, ok := rt.(*types.Con); ok {
		return con.Name
	}
	return ""
}

// lookupMethodDecl finds a method's AST declaration on owner by name.
func (e *bodyCtx) lookupMethodDecl(owner, name string) *ast.Method {
	for _, m := range e.methodsOf[e.typeKey(owner)] {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// adaptReceiver inserts the &/* that Go's method auto-addressing would, so a
// receiver lowered to a shared free function matches its self parameter: a pointer
// for a record's &self/&mut self method, a value otherwise.
func (e *bodyCtx) adaptReceiver(recvExpr ast.Expr, recv goast.Expr, wantPointer bool) goast.Expr {
	_, isRef := types.Force(e.info.Types[recvExpr]).(*types.Ref)
	switch {
	case wantPointer && !isRef:
		return &goast.UnaryExpr{Op: gotoken.AND, X: recv}
	case !wantPointer && isRef:
		return &goast.StarExpr{X: recv}
	default:
		return recv
	}
}

// foreignMethod returns the surfaced signature of an imported Go method when x is
// a call on a foreign-typed receiver (looking through a reference), else nil.
func (e *bodyCtx) foreignMethod(x *ast.MethodCall) *ffi.FnSig {
	rt := types.Force(e.info.Types[x.Recv])
	if ref, ok := rt.(*types.Ref); ok {
		rt = types.Force(ref.Elem)
	}
	con, ok := rt.(*types.Con)
	if !ok {
		return nil
	}
	if ft := e.info.ForeignTypes[con.Name]; ft != nil {
		return ft.Methods[x.Name]
	}
	return nil
}

// foreignStructType returns the surfaced Go struct for t (a foreign record type),
// looking through a reference, or nil if t is not a foreign struct.
func (e *bodyCtx) foreignStructType(t types.Type) *ffi.ForeignType {
	if t == nil {
		return nil
	}
	if ref, ok := types.Force(t).(*types.Ref); ok {
		t = ref.Elem
	}
	con, ok := types.Force(t).(*types.Con)
	if !ok {
		return nil
	}
	if ft := e.info.ForeignTypes[con.Name]; ft != nil && ft.IsStruct {
		return ft
	}
	return nil
}

// foreignFieldGoName maps a rei field name to the Go field name to emit, "" if
// the foreign struct has no such field.
func foreignFieldGoName(ft *ffi.ForeignType, reiName string) string {
	for i := range ft.Fields {
		if ft.Fields[i].ReiName == reiName {
			return ft.Fields[i].GoName
		}
	}
	return ""
}

// marshalToForeignField wraps a value written into a foreign struct field whose
// Go type is a pointer (or pointer-slice): the rei `Option<&T>` / `Slice<Option<&T>>`
// is unwrapped to the `*T` / `[]*T` the field expects (None → nil) — the reverse of
// the read-side nil-safety (DYNAMICS.md §6). Other field types pass through.
func (e *bodyCtx) marshalToForeignField(reiType types.Type, val goast.Expr) goast.Expr {
	con, ok := types.Force(reiType).(*types.Con)
	if !ok {
		return val
	}
	switch con.Name {
	case "Option":
		if ref, ok := types.Force(con.Args[0]).(*types.Ref); ok {
			e.usedFFIUnopt, e.usedOption = true, true
			return call(instantiate(ident("reiUnopt"), []goast.Expr{e.goType(ref.Elem)}), val)
		}
	case "Slice":
		if inner, ok := types.Force(con.Args[0]).(*types.Con); ok && inner.Name == "Option" && len(inner.Args) == 1 {
			if ref, ok := types.Force(inner.Args[0]).(*types.Ref); ok {
				e.usedFFIUnoptS, e.usedOption = true, true
				return call(instantiate(ident("reiUnoptSlice"), []goast.Expr{e.goType(ref.Elem)}), val)
			}
		}
	}
	return val
}

// goInterfaceIdent renders an implemented interface name as a Go type. The
// prelude Error interface is Go's builtin `error`; every other interface is a
// generated Go type of the same name.
func goInterfaceIdent(name string) goast.Expr {
	if name == "Error" {
		return ident("error")
	}
	return ident(name)
}

// adtDecl emits a sealed interface plus one struct per variant (DYNAMICS.md §3).
// The unexported isD() marker makes the variant set closed, which is what the
// match-totality theorem relies on.
func (e *bodyCtx) adtDecl(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	var decls []goast.Decl
	tn := e.goTypeName(e.curStem, td.Name) // Go name of the type (file-qualified on collision)
	// The ADT's interface lists the signatures of the methods defined on it
	// (DYNAMICS.md §3); by Go's structural rule an ADT value then satisfies any
	// interface those methods cover. Each variant carries the same methods via a
	// thin delegator (emitted in implDeclADT).
	methods := &goast.FieldList{List: []*goast.Field{
		{Names: []*goast.Ident{ident("is" + tn)}, Type: &goast.FuncType{Params: &goast.FieldList{}}},
	}}
	for _, m := range e.methodsOf[e.typeKey(td.Name)] {
		if m.Recv == ast.RecvNone {
			continue // an associated function is not part of the instance method set
		}
		methods.List = append(methods.List, e.methodSigField(td.Name, m))
	}
	if derives(td, "Eq") {
		methods.List = append(methods.List, field("Eq", &goast.FuncType{
			Params:  &goast.FieldList{List: []*goast.Field{field("o", instantiate(ident(tn), typeParamArgs(td.Params)))}},
			Results: results(ident("bool")),
		}))
	}
	decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(tn),
		TypeParams: e.boundedTypeParams(td.Name, td.Params),
		Type:       &goast.InterfaceType{Methods: methods},
	}}})
	for _, v := range sum.Variants {
		structName := tn + v.Name
		fields := &goast.FieldList{}
		for i, f := range v.Fields {
			fields.List = append(fields.List, field(variantFieldName(f, i), e.goTypeAST(f.Type)))
		}
		decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name:       ident(structName),
			TypeParams: e.boundedTypeParams(td.Name, td.Params),
			Type:       &goast.StructType{Fields: fields},
		}}})
		// The receiver mentions the type parameters so the method is on the
		// generic struct.
		decls = append(decls, &goast.FuncDecl{
			Recv: &goast.FieldList{List: []*goast.Field{{Type: instantiate(ident(structName), typeParamArgs(td.Params))}}},
			Name: ident("is" + tn),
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
func (e *bodyCtx) typeParams(sch *types.Scheme) *goast.FieldList {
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
// Hash become `comparable`; Ord becomes `cmp.Ordered`; a user interface used as a
// bound becomes that Go interface (so a method call on the bounded parameter is a
// real Go method call). Show/Clone need no constraint — they dispatch via the
// runtime reflection helpers — so a bound consisting only of those yields `any`.
func (e *bodyCtx) goConstraint(caps []*types.Con) goast.Expr {
	if len(caps) == 0 {
		return ident("any")
	}
	var terms []goast.Expr
	seen := map[string]bool{}
	add := func(key string, expr goast.Expr) {
		if !seen[key] {
			seen[key] = true
			terms = append(terms, expr)
		}
	}
	for _, cap := range caps {
		switch cap.Name {
		case "Ord":
			e.imports["cmp"] = true
			add("cmp.Ordered", qualified("cmp", "Ordered"))
		case "Comparable", "Eq", "Hash":
			add("comparable", ident("comparable"))
		case "Show", "Clone":
			// Dispatched via the runtime reflection helpers, so they need no Go
			// constraint; a bound of only Show/Clone yields `any`.
		default:
			if e.interfaces[cap.Name] {
				add(cap.String(), e.goConstraintIface(cap)) // a user interface (or prelude Error)
			}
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

// goConstraintIface renders an interface used as a bound, applying its type
// arguments for a generic interface (e.g. `Iterator[A]`).
func (e *bodyCtx) goConstraintIface(cap *types.Con) goast.Expr {
	base := goInterfaceIdent(cap.Name)
	if len(cap.Args) == 0 {
		return base
	}
	return instantiate(base, e.goTypeArgs(cap.Args))
}

// boundedTypeParams renders a declared record/ADT's Go type-parameter clause,
// lowering each parameter's rei `where` bounds (recorded by sema) to a Go
// constraint (cmp.Ordered / comparable / a user interface) instead of `any`. It is
// used for the type's struct and sealed-interface declarations and for its shared
// method functions, so a generic type's bounds reach Go; method *receivers* still
// use typeParamArgs, since a Go receiver restates parameter names without bounds.
func (e *bodyCtx) boundedTypeParams(typeName string, params []string) *goast.FieldList {
	if len(params) == 0 {
		return nil
	}
	bounds := e.info.TypeParamBounds[typeName]
	fl := &goast.FieldList{}
	for i, p := range params {
		var caps []*types.Con
		if i < len(bounds) {
			caps = bounds[i]
		}
		fl.List = append(fl.List, field(exported(p), e.goConstraint(caps)))
	}
	return fl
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

func (e *bodyCtx) fn(fn *ast.FnDecl) goast.Decl {
	// File-qualified: a same-named `pub fn` in a sibling file is a distinct function
	// with its own signature. A merged multi-file package keys FnScheme by
	// (file, name); a single unmerged module keys it bare (no intra-file collision
	// is possible), so fall back to the bare name there.
	sch := e.info.FnScheme[sema.FnSchemeKey(e.curStem, fn.Name)]
	if sch == nil {
		sch = e.info.FnScheme[fn.Name]
	}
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
		Name: ident(e.fnDeclName(fn)),
		Type: ft,
		Body: &goast.BlockStmt{List: e.blockStmts(fn.Body, result.Result, placement{})}, // body shares the parameter scope
	}
}

// block emits a nested block, which is its own Go scope.
func (e *bodyCtx) block(b *ast.Block, expected types.Type, place placement) []goast.Stmt {
	e.pushScope()
	defer e.popScope()
	return e.blockStmts(b, expected, place)
}

// blockStmts emits a block's statements without opening a new scope — used for a
// function/method body, which in Go shares the parameters' scope. The block's
// trailing expression becomes a `return` (or a bare statement when the expected
// type is Unit), per result-placement (DYNAMICS.md §4).
func (e *bodyCtx) blockStmts(b *ast.Block, expected types.Type, place placement) []goast.Stmt {
	last := len(b.Stmts) - 1
	hasValue := b.HasValue
	var out []goast.Stmt
	for i, s := range b.Stmts {
		if u, ok := s.(*ast.UseStmt); ok {
			return append(out, e.useStmt(u, expected, place)...) // the use (and its continuation) is the block's tail
		}
		if i == last && hasValue {
			out = append(out, e.tailStmt(s.(*ast.ExprStmt).X, expected, place)...)
			continue
		}
		out = append(out, e.stmt(s, b.Stmts[i+1:])...)
	}
	return out
}

// placement decides how a tail value (the result of a return/binding context) is
// emitted: returned (the zero value), assigned to a Go name, or — in a Unit
// context — left as a bare expression statement. Threading it through the
// statement emitters lets a `match`/`if`/block lower its Go switch/if straight
// into the surrounding `return`/binding, so the IIFE is reserved for genuinely
// nested expression positions (REVIEW.md codegen L5).
type placement struct {
	assignTo string // non-empty: emit `name = v`
	bare     bool   // assignTo=="" and bare: emit a bare expression statement (Unit)
	// otherwise (the zero value): emit `return v`
}

// placeValue emits a single already-built Go value into the given tail placement.
func placeValue(place placement, v goast.Expr) goast.Stmt {
	switch {
	case place.assignTo != "":
		return &goast.AssignStmt{Lhs: []goast.Expr{ident(place.assignTo)}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{v}}
	case place.bare:
		return &goast.ExprStmt{X: v}
	default:
		return ret(v)
	}
}

// tailStmt emits a trailing value position into the given placement. A `match`/`if`/
// block is lowered directly into that placement (no IIFE) so its arms `return`/assign
// in place; any other expression is emitted as a value and routed through the
// placement. A Unit context emits a bare expression statement.
//
// The if-chain match form (guards, list/nested patterns) terminates each matched
// arm with a bare `return` to break out of the chain, which is only correct in a
// `return` placement; in an assign/bare placement such a match keeps the IIFE.
func (e *bodyCtx) tailStmt(x ast.Expr, expected types.Type, place placement) []goast.Stmt {
	switch x := x.(type) {
	case *ast.MatchExpr:
		if place.isReturn() || !matchNeedsIfChain(x) {
			return e.switchStmts(x, expected, place)
		}
	case *ast.IfExpr:
		return e.ifStmts(x, expected, place)
	case *ast.UnsafeExpr:
		return e.tailStmt(x.Body, expected, place) // transparent to its block
	case *ast.Block:
		// A rei block is its own scope; wrap the inlined statements in a Go block
		// (when they declare names) so a block-local binder cannot collide with a
		// parameter/outer binding of the same name.
		inner := e.block(x, expected, place)
		if len(inner) == 0 {
			return nil
		}
		return []goast.Stmt{blockIfBinds(inner)}
	}
	if place.assignTo == "" && (types.IsUnit(expected) || expected == nil) {
		if isUnitLiteral(x) {
			return nil // Unit context: a bare `()` produces no statement
		}
		return []goast.Stmt{&goast.ExprStmt{X: e.expr(x)}}
	}
	return []goast.Stmt{placeValue(place, e.expr(x))}
}

// isReturn reports whether the placement is the default `return v` form.
func (p placement) isReturn() bool { return p.assignTo == "" && !p.bare }

// tailControlFlow returns x when it is a control-flow expression (match/if/block)
// that tailStmt can lower directly into a placement, else nil. An if-chain match
// is excluded for the non-return placements (see tailStmt), but that check lives
// in tailStmt; here we only classify the syntactic shape.
func tailControlFlow(x ast.Expr) ast.Expr {
	switch x := x.(type) {
	case *ast.MatchExpr:
		if matchNeedsIfChain(x) {
			return nil // an if-chain match cannot assign-in-place (it `return`s to break)
		}
		return x
	case *ast.IfExpr, *ast.Block, *ast.UnsafeExpr:
		return x // `unsafe { … }` is transparent to its block (tailStmt unwraps it)
	}
	return nil
}

// useStmt emits a `use`. The recognized Result/Option combinators become an
// early return (DYNAMICS.md §5); any other callback uses the general desugaring
// (a trailing closure), which is semantically identical (DYNAMICS.md §8.4).
func (e *bodyCtx) useStmt(u *ast.UseStmt, expected types.Type, place placement) []goast.Stmt {
	info := e.info.Uses[u]
	if info == nil {
		panic(unsupportedErr("internal: unresolved use binding"))
	}
	if info.Module != "" {
		return e.useEarlyReturn(info, expected, place)
	}
	return e.tailStmt(info.Call, expected, place)
}

// letDecl emits a `let` binding. A numeric annotation pins the Go width:
// `let n: Int64 = 5` must become `var n int64 = 5`, since `n := 5` would let Go
// default the untyped constant to `int`. Other annotations don't change the
// inferred Go type, so they stay an idiomatic `:=`.
func (e *bodyCtx) letDecl(goName string, s *ast.LetStmt, rhs goast.Expr) goast.Stmt {
	if s.Type != nil {
		// Interface widening: when the binding's declared type lowers to a Go
		// interface (Dynamic, the Error interface, a declared interface, or a
		// sealed ADT) but the initializer has a concrete type, bind at the declared
		// type so Go boxes the value (`var d any = 42`). A bare `:=` would infer the
		// concrete type, and a later type-assertion (`as<T>`) or `match` on the
		// binding would be ill-typed Go. This is checked before the numeric pin
		// below, which keys on the (concrete) initializer type and would otherwise
		// mis-pin `let d: Dynamic = 42` to `int`.
		if e.isGoInterfaceAnnot(s.Type) {
			return varDecl(goName, e.goTypeAST(s.Type), rhs)
		}
		if t := e.info.Types[s.Init]; t != nil && (types.IsIntegral(t) || types.IsFloating(t)) {
			return varDecl(goName, e.goType(t), rhs)
		}
	}
	// An unannotated constructor RHS lowers to a *concrete* variant struct; if its
	// type is an ADT (a sealed interface), bind it at the interface type — else Go
	// `:=` infers the concrete variant and a later `match` (a type-switch, which
	// requires an interface) would not type-check. (The annotated case is handled
	// by the interface-widening branch above.)
	if _, isCon := s.Init.(*ast.Constructor); isCon {
		if t := types.Force(e.info.Types[s.Init]); t != nil {
			if con, ok := t.(*types.Con); ok && e.isADT(con) {
				return varDecl(goName, e.goType(t), rhs)
			}
		}
	}
	return define(ident(goName), rhs)
}

// isGoInterfaceAnnot reports whether a `let` type annotation lowers to a Go
// interface, so a concrete initializer must be boxed by binding at the annotated
// type (see letDecl). The interface-typed forms are Dynamic (Go `any`), the
// prelude Error, the Option/Result ADTs, any declared interface, and any sealed
// ADT declared in this module.
func (e *bodyCtx) isGoInterfaceAnnot(t ast.Type) bool {
	nt, ok := t.(*ast.NamedType)
	if !ok || nt.Module != "" {
		return false
	}
	switch nt.Name {
	case "Dynamic", "Error", "Option", "Result":
		return true
	}
	return e.interfaces[nt.Name] || e.isADTName(nt.Name)
}

// varDecl emits `var name Type = value` (used where a `:=` would infer the wrong
// Go type — a pinned numeric width, or an ADT interface over a concrete variant).
// A nil value emits a declaration-only `var name Type` (zero-initialized), used
// when a following statement-context match/if/block assigns the binding in place.
func varDecl(name string, goType, value goast.Expr) goast.Stmt {
	spec := &goast.ValueSpec{
		Names: []*goast.Ident{ident(name)},
		Type:  goType,
	}
	if value != nil {
		spec.Values = []goast.Expr{value}
	}
	return &goast.DeclStmt{Decl: &goast.GenDecl{Tok: gotoken.VAR, Specs: []goast.Spec{spec}}}
}

// stmt emits one statement; rest is the statements that follow it in the block,
// used to detect (and mask) unused `let` bindings, which Go rejects.
func (e *bodyCtx) stmt(s ast.Stmt, rest []ast.Stmt) []goast.Stmt {
	switch s := s.(type) {
	case *ast.LetStmt:
		switch p := s.Pat.(type) {
		case *ast.BindPat:
			// `let x = match/if/block …` with an RHS that does not mention x lowers
			// to `var x T` + a Go switch/if/block that assigns x directly (no IIFE).
			// When the RHS mentions x (self-shadowing) the references must resolve to
			// the *old* binding, so fall through to the IIFE form below.
			if ctrl := tailControlFlow(s.Init); ctrl != nil && !mentions(p.Name, s.Init) {
				if rt := e.info.Types[s.Init]; rt != nil && !types.IsUnit(rt) {
					goName := e.declare(p.Name)
					out := []goast.Stmt{varDecl(goName, e.goType(rt), nil)}
					out = append(out, e.tailStmt(ctrl, rt, placement{assignTo: goName})...)
					if !mentionsAny(p.Name, rest) {
						out = append(out, blank(ident(goName)))
					}
					return out
				}
			}
			rhs := e.expr(s.Init)       // evaluate before declaring, so a shadowing
			goName := e.declare(p.Name) // RHS reference resolves to the old binding
			out := []goast.Stmt{e.letDecl(goName, s, rhs)}
			if !mentionsAny(p.Name, rest) {
				out = append(out, blank(ident(goName))) // rei allows unused bindings; Go does not
			}
			return out
		case *ast.WildcardPat:
			return []goast.Stmt{blank(e.expr(s.Init))}
		default:
			// Tuple / record / nested irrefutable destructuring binds through the
			// shared lowerPattern (irrefutableBinds) — the single source of truth for
			// pattern binding — so e.g. `let (a, { x, y }) = …` binds the record
			// fields instead of emitting a placeholder that references unbound names.
			// The RHS is evaluated into tmp first, so a self-shadowing `let (x, y) =
			// (y, x)` still resolves its references to the outer bindings.
			tmp := e.freshTmp()
			out := []goast.Stmt{define(ident(tmp), e.expr(s.Init))}
			return append(out, e.irrefutableBinds(s.Pat, ident(tmp))...)
		}
	case *ast.ExprStmt:
		if isUnitLiteral(s.X) {
			return nil
		}
		// A statement-position match/if/block is Unit-typed (its value is
		// discarded); lower it directly to a Go switch/if/block instead of an IIFE.
		switch x := s.X.(type) {
		case *ast.MatchExpr:
			if !matchNeedsIfChain(x) {
				return e.switchStmts(x, e.info.Types[x], placement{bare: true})
			}
		case *ast.IfExpr:
			return e.ifStmts(x, e.info.Types[x], placement{bare: true})
		case *ast.Block:
			return e.block(x, e.info.Types[x], placement{bare: true})
		}
		return []goast.Stmt{&goast.ExprStmt{X: e.expr(s.X)}}
	case *ast.AssignStmt:
		return []goast.Stmt{&goast.AssignStmt{
			Lhs: []goast.Expr{e.expr(s.LValue)},
			Tok: assignToks[s.Op],
			Rhs: []goast.Expr{e.expr(s.Value)},
		}}
	default:
		panic(unsupportedErr("internal: unexpected statement %T", s))
	}
}

func isUnitLiteral(x ast.Expr) bool {
	lit, ok := x.(*ast.Literal)
	return ok && lit.Lit == "()"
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
	case *ast.Downcast:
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
	case *ast.SliceExpr:
		return mentions(name, x.Recv) ||
			(x.Low != nil && mentions(name, x.Low)) ||
			(x.High != nil && mentions(name, x.High))
	case *ast.FieldAccess:
		return mentions(name, x.Recv)
	case *ast.TupleField:
		return mentions(name, x.Recv)
	case *ast.MethodCall:
		return mentions(name, x.Recv) || mentionsExprs(name, x.Args)
	case *ast.TupleLit:
		return mentionsExprs(name, x.Elems)
	case *ast.SliceLit:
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
func (e *bodyCtx) exprs(xs []ast.Expr) []goast.Expr {
	out := make([]goast.Expr, len(xs))
	for i, x := range xs {
		out[i] = e.expr(x)
	}
	return out
}

// identExpr emits a value identifier. A reference to a generic function carries
// explicit Go type arguments (recorded in Info.CallTypeArgs, in scheme-variable
// order) so the call never relies on Go's own inference. Go cannot recover a type
// parameter that appears only inside a generic-interface-typed argument (an ADT,
// Option, or Result value — DYNAMICS.md §3/§6), nor instantiate a generic
// function passed as a value; supplying the arguments explicitly makes every
// generic call well-typed Go uniformly. If any argument is still an unbound meta
// (it never happens for a well-typed program), we fall back to bare inference.
func (e *bodyCtx) identExpr(x *ast.Ident) goast.Expr {
	base := ident(e.goIdent(x.Name))
	targs := e.info.CallTypeArgs[x]
	if len(targs) == 0 || !allResolved(targs) {
		return base
	}
	return instantiate(base, e.goTypeArgs(targs))
}

// allResolved reports whether every type is fully solved (no unbound unification
// variable remains), so it can be emitted as a concrete Go type argument.
func allResolved(ts []types.Type) bool {
	for _, t := range ts {
		if hasUnboundMeta(t) {
			return false
		}
	}
	return true
}

func hasUnboundMeta(t types.Type) bool {
	switch t := types.Force(t).(type) {
	case *types.Meta:
		return true // Force returns a bare *Meta only when it is unbound
	case *types.Con:
		for _, a := range t.Args {
			if hasUnboundMeta(a) {
				return true
			}
		}
	case *types.Fn:
		for _, p := range t.Params {
			if hasUnboundMeta(p) {
				return true
			}
		}
		return hasUnboundMeta(t.Result)
	case *types.Ref:
		return hasUnboundMeta(t.Elem)
	case *types.Tuple:
		for _, el := range t.Elems {
			if hasUnboundMeta(el) {
				return true
			}
		}
	}
	return false
}

func (e *bodyCtx) expr(x ast.Expr) goast.Expr {
	switch x := x.(type) {
	case *ast.Literal:
		return literalGo(x)
	case *ast.Ident:
		return e.identExpr(x)
	case *ast.Paren:
		return e.expr(x.X)
	case *ast.Ascription:
		return e.expr(x.X)
	case *ast.Downcast:
		return e.downcast(x)
	case *ast.Binary:
		return e.binary(x)
	case *ast.Unary:
		// References over a Slice are erased: a Go slice header already aliases its
		// backing array, so `&s`/`&mut s` is the slice value and `*r` (r: &Slice) is
		// likewise the slice — no Go `&`/`*`.
		if x.Op == token.AMP && isSliceType(e.info.Types[x.X]) {
			return e.expr(x.X)
		}
		if x.Op == token.STAR && isSliceType(e.info.Types[x]) {
			return e.expr(x.X)
		}
		return unaryExpr(x.Op, e.expr(x.X))
	case *ast.Call:
		return e.callExpr(x)
	case *ast.FieldAccess:
		// `Type.member` (bare type) is a first-class static member — a method or
		// associated function as a function value (form A). Materialize it.
		if con, ok := x.Recv.(*ast.Constructor); ok && con.Con.Type == nil && !con.Con.Leading &&
			len(con.Args) == 0 && len(con.Fields) == 0 &&
			(e.isADTName(con.Con.Name) || e.info.Records[con.Con.Name]) {
			return e.staticMemberValue(con.Con.Name, x)
		}
		// `pkg.name` referencing a surfaced foreign constant or var emits the
		// qualified Go identifier (e.g. math.Pi), not a struct field access.
		if id, ok := x.Recv.(*ast.Ident); ok {
			if pkg := e.info.FFI[id.Name]; pkg != nil {
				if v, ok := pkg.Values[x.Name]; ok {
					e.imports[pkg.Path] = true
					return qualified(pkg.Name, v.GoName)
				}
			}
		}
		// A field of a foreign Go struct uses the field's surfaced Go name.
		if ft := e.foreignStructType(e.info.Types[x.Recv]); ft != nil {
			if gn := foreignFieldGoName(ft, x.Name); gn != "" {
				return sel(e.expr(x.Recv), gn)
			}
		}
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
	case *ast.SliceLit:
		return e.sliceLit(x)
	case *ast.Index:
		return &goast.IndexExpr{X: e.expr(x.Recv), Index: e.expr(x.Index)}
	case *ast.SliceExpr:
		return e.sliceExpr(x)
	case *ast.Block:
		return e.blockValue(x)
	case *ast.UnsafeExpr:
		return e.expr(x.Body) // `unsafe { … }` evaluates to its block value
	default:
		panic(unsupportedErr("internal: unexpected expression %T", x))
	}
}

func (e *bodyCtx) binary(x *ast.Binary) goast.Expr {
	// `f $ x` is function application: emit the call the checker desugared and
	// recorded, reusing the ordinary Call lowering (GRAMMAR.md §8).
	if x.Op == token.DOLLAR {
		if eff, ok := e.info.Apps[x]; ok {
			return e.expr(eff)
		}
		return e.callParts(x.Left, []ast.Expr{x.Right}) // fallback, mirrors pipe()
	}
	left := e.expr(x.Left)
	right := e.expr(x.Right)
	if (x.Op == token.EQ || x.Op == token.NEQ) && e.hasDerivedEq(e.info.Types[x.Left]) {
		eq := call(sel(binaryOperand(left), "Eq"), right)
		if x.Op == token.NEQ {
			return &goast.UnaryExpr{Op: gotoken.NOT, X: eq}
		}
		return eq
	}
	// An ordering comparison on a derive(Ord) type lowers through the generated
	// comparator (Go cannot `<` two interface/struct values): `reiCmp_T(a, b) <op> 0`.
	if isOrderingOp(x.Op) {
		if con, ok := types.Force(e.info.Types[x.Left]).(*types.Con); ok && e.ordTypes[e.typeKey(con.Name)] {
			cmp := call(instantiate(ident(ordCmpName(e.typeKey(con.Name))), e.goTypeArgs(con.Args)), left, right)
			return binaryExpr(x.Op, cmp, intLit(0))
		}
	}
	return binaryExpr(x.Op, left, right)
}

func isOrderingOp(op token.Kind) bool {
	switch op {
	case token.LT, token.GT, token.LE, token.GE:
		return true
	}
	return false
}

func (e *bodyCtx) hasDerivedEq(t types.Type) bool {
	con, ok := types.Force(t).(*types.Con)
	return ok && e.eqTypes[e.typeKey(con.Name)]
}

// recordLit emits `D[args]{ Field: v, … }` (DYNAMICS.md §3); type arguments come
// from the type the checker inferred for the literal.
func (e *bodyCtx) recordLit(x *ast.RecordLit) goast.Expr {
	// A foreign Go struct: emit `pkg.T{GoField: v, …}` with the surfaced Go field
	// names, registering the package import (DYNAMICS.md §6).
	if ft := e.foreignStructType(e.info.Types[x]); ft != nil {
		e.imports[ft.ImportPath] = true
		lit := &goast.CompositeLit{Type: qualified(ft.PkgName, x.Type.Name)}
		for _, fi := range x.Fields {
			gn, val := exported(fi.Name), e.fieldValue(fi)
			for i := range ft.Fields {
				if ft.Fields[i].ReiName == fi.Name {
					gn = ft.Fields[i].GoName
					val = e.marshalToForeignField(ft.Fields[i].Type, val)
					break
				}
			}
			lit.Elts = append(lit.Elts, &goast.KeyValueExpr{Key: ident(gn), Value: val})
		}
		return lit
	}
	var base goast.Expr = ident(e.goTypeName(e.curStem, x.Type.Name))
	if x.Type.Module != "" {
		if mod := e.info.ReiModules[x.Type.Module]; mod != nil {
			if mod.SamePackage {
				base = ident(e.goTypeName(x.Type.Module, x.Type.Name)) // sibling: same-package record
			} else {
				e.imports[mod.GoImportPath] = true
				base = qualified(mod.GoPkgName, x.Type.Name)
			}
		} else {
			base = qualified(x.Type.Module, x.Type.Name)
		}
	}
	lit := &goast.CompositeLit{Type: instantiate(base, e.typeArgsOf(x))}
	for _, fi := range x.Fields {
		val := e.fieldValue(fi)
		lit.Elts = append(lit.Elts, &goast.KeyValueExpr{Key: ident(exported(fi.Name)), Value: val})
	}
	return lit
}

// recordUpd emits a copy-and-override IIFE, since Go has no struct-update syntax.
func (e *bodyCtx) recordUpd(x *ast.RecordUpd) goast.Expr {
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
func (e *bodyCtx) fieldValue(fi *ast.FieldInit) goast.Expr {
	if fi.Value != nil {
		return e.expr(fi.Value)
	}
	return ident(e.resolve(fi.Name))
}

// typeArgsOf renders the `[T, …]` instantiation for a record/constructor literal
// from the type the checker recorded, or nil when non-generic.
func (e *bodyCtx) typeArgsOf(x ast.Expr) []goast.Expr {
	con, ok := types.Force(e.info.Types[x]).(*types.Con)
	if !ok || len(con.Args) == 0 {
		return nil
	}
	return e.goTypeArgs(con.Args)
}

// goIdent resolves a value reference to its Go identifier: a local binding (which
// shadows a function of the same name), else a function name, else the escaped
// name.
func (e *bodyCtx) goIdent(name string) string {
	for _, v := range slices.Backward(e.scopes) {
		if g, ok := v[name]; ok {
			return g // a local binding shadows a function of the same name
		}
	}
	if g, ok := e.topName(e.curStem, name); ok {
		return g // a top-level function of the current file (file-qualified on collision)
	}
	return goSafe(name)
}

// topKey / topName index the package-wide top-level name table, the single source
// of truth for a top-level function's Go name: external decls keep a clean exported
// name; package-internal/file-private ones are unexported and file-qualified only
// when two files would otherwise collide (MODULES.md §6, plan §D).
func (p *Package) topKey(stem, name string) string { return stem + "\x00" + name }

func (p *Package) topName(stem, name string) (string, bool) {
	g, ok := p.topNames[p.topKey(stem, name)]
	return g, ok
}

// goTypeName is the Go name of a local package type declared in file `stem`: the
// package-wide table entry (file-qualified if it collides with another file's type),
// else the name verbatim for a prelude/builtin/imported type not in the table.
func (p *Package) goTypeName(stem, name string) string {
	if g, ok := p.topName(stem, name); ok {
		return g
	}
	return name
}

// typeKey maps a type name — possibly module-qualified the way sema records it
// (`T` local, `sib.T` a sibling file, `pkg.T` an imported module) — to the key under
// which its structure is indexed: the resolved Go name for a local/sibling type
// (file-qualified on collision), or the qualified name verbatim for an imported one
// (matching how imported types are indexed in buildPackage). Mirrors variantType.
func (e *bodyCtx) typeKey(adt string) string {
	if i := strings.IndexByte(adt, '.'); i > 0 {
		if e.samePkg[adt[:i]] {
			return e.goTypeName(adt[:i], adt[i+1:])
		}
		return adt // an imported "pkg.Type"
	}
	return e.goTypeName(e.curStem, adt)
}

// indexTypes records each local type's structure — variants, methods, derived traits,
// and type parameters — under its resolved Go name, so two files' same-named
// (file-qualified) types stay distinct. It runs after the name table is built. For a
// non-colliding type the Go name is its rei name, so every key (and all output) is
// byte-for-byte unchanged from indexing by the bare name.
func (p *Package) indexTypes(order []string, files map[string]*ast.Module) {
	for _, stem := range order {
		f := files[stem]
		if f == nil {
			continue
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.TypeDecl:
				gn := p.goTypeName(stem, d.Name)
				p.typeParamNames[gn] = d.Params
				if derives(d, "Eq") {
					p.eqTypes[gn] = true
				}
				if derives(d, "Ord") {
					p.ordTypes[gn] = true
				}
				if sum, ok := d.Body.(*ast.SumBody); ok {
					p.adtVariants[gn] = sum.Variants
					for _, v := range sum.Variants {
						p.variants[gn+"."+v.Name] = v
					}
				}
			case *ast.ImplDecl:
				gn := p.goTypeName(stem, d.Type.Name)
				p.methodsOf[gn] = append(p.methodsOf[gn], d.Methods...)
			}
		}
	}
}

// buildTopNames assigns every top-level function and type its package-unique Go name
// (Go has one identifier namespace, so functions and types are resolved together).
// The result is the single source of truth consulted by both declarations and
// references (DRY: no name is re-derived).
//
// The base Go name follows current rei conventions so non-colliding single-file
// output is byte-identical: an external function is exported (PascalCase); a type
// keeps its (capitalized) name; a package-internal/file-private function is its
// lower-case name. A name is then file-qualified (`stem_Name`) ONLY when two files
// would otherwise emit the same Go identifier — never a numeric suffix (plan §D) —
// and that qualification falls on the package-internal/file-private declarations
// (an external name is the package's public API and never mangled; two files
// exporting the same external name is an error).
func (p *Package) buildTopNames(order []string, files map[string]*ast.Module) {
	type ent struct {
		stem, name, base string
		ext              bool
	}
	var ents []ent
	internal := map[string]int{}   // non-external base name -> count
	extBase := map[string]string{} // external base name -> declaring stem (dup => error)
	for _, stem := range order {
		f := files[stem]
		if f == nil {
			continue
		}
		for _, d := range f.Decls {
			var name string
			isType := false
			switch d := d.(type) {
			case *ast.FnDecl:
				name = d.Name
				if name == "main" {
					p.topNames[p.topKey(stem, "main")] = "main" // the Go entry point is never renamed
					continue
				}
			case *ast.TypeDecl:
				name, isType = d.Name, true
			case *ast.UsingDecl:
				if d.Value == nil {
					continue // a type alias keeps its name verbatim; only value re-exports are value names
				}
				name = d.Name // a value re-export is a function-like top-level name
			default:
				continue
			}
			ext := p.external[p.topKey(stem, name)]
			// A type keeps its (capitalized) name verbatim — exported by default,
			// Go-idiomatic and byte-for-byte unchanged from today; a function is
			// exported (PascalCase) only when external, else its lower-case name.
			base := goSafe(name)
			switch {
			case isType:
				base = name
			case ext:
				base = exported(name)
			}
			ents = append(ents, ent{stem, name, base, ext})
			if ext {
				if prev, dup := extBase[base]; dup {
					panic(unsupportedErr("files %q and %q both export %q as the package's external API; rename one", prev, stem, name))
				}
				extBase[base] = stem
			} else {
				internal[base]++
			}
		}
	}
	for _, en := range ents {
		goName := en.base
		// Qualify a non-external declaration whose Go name collides with another file's
		// (internal or external). Stems are unique and a file's own names are unique
		// (sema), so the file-qualified form is itself unique within the package.
		if !en.ext && (internal[en.base] > 1 || extBase[en.base] != "") {
			goName = goSafe(en.stem) + "_" + en.base
		}
		p.topNames[p.topKey(en.stem, en.name)] = goName
	}
}

func (e *bodyCtx) callExpr(c *ast.Call) goast.Expr { return e.callParts(c.Fn, c.Args) }

// callParts emits an application of fn to args, used by both call and pipe.
func (e *bodyCtx) callParts(fn ast.Expr, args []ast.Expr) goast.Expr {
	if id, ok := fn.(*ast.Ident); ok {
		if goCall, ok := e.builtinCall(id.Name, args); ok {
			return goCall
		}
	}
	return call(e.expr(fn), e.exprs(args)...)
}

// pipe emits the desugared application the checker recorded for `x |> f(ā)`.
func (e *bodyCtx) pipe(p *ast.Pipe) goast.Expr {
	if eff, ok := e.info.Pipes[p]; ok {
		return e.expr(eff)
	}
	return e.callParts(p.Right, []ast.Expr{p.Left}) // fallback
}

// builtinCall maps the minimal prelude built-ins to Go. print_int/print_string
// are program *output* (stdout), so they render through Go's fmt.Println — a
// passthrough that prints an Int as `42` and a String as `hello`. This is
// deliberately NOT reiShow (the rei-flavored renderer behind debug.print, which
// quotes strings and writes to stderr): the two serve different purposes
// (program output vs. debug trace), so they keep their own rendering paths
// (REVIEW.md sema L3).
func (e *bodyCtx) builtinCall(name string, reiArgs []ast.Expr) (goast.Expr, bool) {
	switch name {
	case "print_int", "print_string":
		e.imports["fmt"] = true
		return call(qualified("fmt", "Println"), e.exprs(reiArgs)...), true
	}
	return nil, false
}

// fnDeclName is the Go name for a top-level function *declaration*: the package-wide
// table entry for the file currently being emitted (e.curStem), which already
// accounts for export level and file-qualification. It falls back to goFuncName for
// any function emitted outside the per-file pass.
func (e *bodyCtx) fnDeclName(fn *ast.FnDecl) string {
	if g, ok := e.topName(e.curStem, fn.Name); ok {
		return g
	}
	return goFuncName(fn)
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

// exported maps a rei value/field/function name to its exported Go name. rei
// permits snake_case (GRAMMAR §3 makes the choice a lint, not a requirement), so
// a single rule applies uniformly to every exported name: drop underscores and
// PascalCase each segment (`map_err` -> `MapErr`, `is_record` -> `IsRecord`).
// Because both the declaration site and every reference route through this one
// function, the mapping stays coherent for fields, variants, constructors, and
// cross-module calls without a snake/Pascal hybrid leaking into the Go API.
func exported(name string) string {
	if name == "" {
		return name
	}
	var b strings.Builder
	b.Grow(len(name))
	upcomingUpper := true
	for _, r := range name {
		if r == '_' {
			upcomingUpper = true
			continue
		}
		if upcomingUpper {
			b.WriteRune(unicode.ToUpper(r))
			upcomingUpper = false
		} else {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		// An all-underscore name (e.g. `_`) has no exported spelling; fall back to
		// the original so the result is still a valid, distinct identifier.
		return name
	}
	return b.String()
}

// variantFieldName is the Go struct field name for the i-th field of an ADT
// variant. A positional field (written `C(T, …)`, so no source label) uses the
// tuple-style `F0, F1, …` convention on its own dedicated struct; a record-form
// field (`C { f: T, … }`) uses its exported label.
func variantFieldName(f *ast.Field, i int) string {
	if f.Name == "" {
		return fmt.Sprintf("F%d", i)
	}
	return exported(f.Name)
}

// goType translates a rei type to Go (DYNAMICS.md §2), tracking which runtime
// types (Option/Result/TupleN) the program uses so the prelude can be emitted
// on demand.
// goScalar maps a rei base scalar type name to its Go type, mirroring the full
// numeric width set of DYNAMICS.md §6. Shared by goType (checked types) and
// goTypeAST (surface types) so the two never drift.
func goScalar(name string) (goast.Expr, bool) {
	switch name {
	case "Int":
		return ident("int"), true
	case "Int8":
		return ident("int8"), true
	case "Int16":
		return ident("int16"), true
	case "Int32":
		return ident("int32"), true
	case "Int64":
		return ident("int64"), true
	case "Uint":
		return ident("uint"), true
	case "Uint16":
		return ident("uint16"), true
	case "Uint32":
		return ident("uint32"), true
	case "Uint64":
		return ident("uint64"), true
	case "Float":
		return ident("float64"), true
	case "Float32":
		return ident("float32"), true
	case "String":
		return ident("string"), true
	case "Bool":
		return ident("bool"), true
	case "Byte":
		return ident("byte"), true
	case "Unit":
		return unitType(), true
	case "Dynamic":
		return ident("any"), true
	}
	return nil, false
}

// isSliceType reports whether t is the builtin Slice<…> (Go []T). References over
// it are codegen no-ops (Go slice headers already alias their backing array).
func isSliceType(t types.Type) bool {
	con, ok := types.Force(t).(*types.Con)
	return ok && con.Name == "Slice"
}

// sliceExpr lowers a range slice `recv[lo..hi]` to a Go reslice `recv[lo:hi]`,
// which shares the backing array. Open bounds drop the corresponding index; an
// inclusive `..=hi` becomes `hi+1`.
func (e *bodyCtx) sliceExpr(x *ast.SliceExpr) goast.Expr {
	se := &goast.SliceExpr{X: e.expr(x.Recv)}
	if x.Low != nil {
		se.Low = e.expr(x.Low)
	}
	if x.High != nil {
		hi := e.expr(x.High)
		if x.Inclusive {
			hi = &goast.BinaryExpr{X: hi, Op: gotoken.ADD, Y: &goast.BasicLit{Kind: gotoken.INT, Value: "1"}}
		}
		se.High = hi
	}
	return se
}

func (e *bodyCtx) goType(t types.Type) goast.Expr {
	switch t := types.Force(t).(type) {
	case *types.Con:
		if g, ok := goScalar(t.Name); ok {
			return g
		}
		switch t.Name {
		case "Slice":
			return &goast.ArrayType{Elt: e.goType(t.Args[0])}
		case "Map":
			return &goast.MapType{Key: e.goType(t.Args[0]), Value: e.goType(t.Args[1])}
		case "Chan":
			return &goast.ChanType{Dir: goast.SEND | goast.RECV, Value: e.goType(t.Args[0])}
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
		if isSliceType(t.Elem) {
			return e.goType(t.Elem) // a reference to a Slice is the slice itself (Go slices alias)
		}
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
func (e *bodyCtx) foreignType(name string, args []goast.Expr) goast.Expr {
	if i := strings.IndexByte(name, '.'); i > 0 {
		if e.samePkg[name[:i]] {
			// Same Go package (sibling file): bare name via the package-wide table,
			// so a file-qualified type stays consistent with its declaration.
			return instantiate(ident(e.goTypeName(name[:i], name[i+1:])), args)
		}
		// A type from an imported rei package: register that package's Go import so
		// the reference (`pkg.T`) resolves. (noteForeign covers Go FFI packages; a
		// rei dependency's import path lives in ReiTypeModules.)
		if mod := e.info.ReiTypeModules[name[:i]]; mod != nil && mod.GoImportPath != "" {
			e.imports[mod.GoImportPath] = true
		}
		e.noteForeign(name)
		return instantiate(qualified(name[:i], name[i+1:]), args)
	}
	return instantiate(ident(e.goTypeName(e.curStem, name)), args) // local to the current file
}

// noteForeign registers the Go import for a qualified name like "geom.Shape"
// that refers to an imported rei module, so the package selector resolves. It is
// a no-op for unqualified (local) names.
func (e *bodyCtx) noteForeign(qualified string) {
	if i := strings.IndexByte(qualified, '.'); i > 0 {
		if imp, ok := e.foreignImport[qualified[:i]]; ok {
			e.imports[imp] = true
		}
	}
}

// tupleName is the generated struct name for an n-ary tuple.
func tupleName(n int) string { return fmt.Sprintf("Tuple%d", n) }

// goTypeArgs renders a list of type arguments, or nil for none.
func (e *bodyCtx) goTypeArgs(args []types.Type) []goast.Expr {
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
// and method signatures where the checker's resolved type is not threaded
// through. A type-level reference to Option/Result is enough to require its
// runtime alias+import, even when no constructor is used (so a field typed
// `Option<T>` compiles on its own).
func (e *bodyCtx) goTypeAST(t ast.Type) goast.Expr {
	switch t := t.(type) {
	case *ast.NamedType:
		if t.Module == "" {
			switch t.Name {
			case "Option":
				e.usedOption = true
			case "Result":
				e.usedResult = true
			}
			if len(t.Args) == 0 {
				if g, ok := goScalar(t.Name); ok {
					return g
				}
			}
		}
		switch t.Name {
		case "Slice":
			return &goast.ArrayType{Elt: e.goTypeAST(t.Args[0])}
		case "Map":
			return &goast.MapType{Key: e.goTypeAST(t.Args[0]), Value: e.goTypeAST(t.Args[1])}
		case "Chan":
			return &goast.ChanType{Dir: goast.SEND | goast.RECV, Value: e.goTypeAST(t.Args[0])}
		case "Error":
			return ident("error") // the prelude Error interface is Go's error (DYNAMICS.md §6)
		}
		args := make([]goast.Expr, len(t.Args))
		for i, a := range t.Args {
			args[i] = e.goTypeAST(a)
		}
		var base goast.Expr
		switch {
		case t.Module != "" && !e.samePkg[t.Module]:
			// Another package — register its Go import so `pkg.T` resolves. A type used
			// only in type position (a struct field, a signature) still needs its
			// package imported, just like a called function does.
			if mod := e.info.ReiModules[t.Module]; mod != nil {
				e.imports[mod.GoImportPath] = true
				base = qualified(mod.GoPkgName, t.Name) // an imported rei package
			} else {
				e.noteForeign(t.Module + "." + t.Name)
				base = qualified(t.Module, t.Name) // a Go (FFI) package
			}
		case t.Module != "":
			base = ident(e.goTypeName(t.Module, t.Name)) // same-package sibling file
		default:
			base = ident(e.goTypeName(e.curStem, t.Name)) // local to the current file
		}
		return instantiate(base, args)
	case *ast.VarType:
		if e.eraseTParams[t.Name] {
			return ident("any") // a generic method's own type param, erased on the Go method
		}
		return ident(exported(t.Name))
	case *ast.RefType:
		if nt, ok := t.Elem.(*ast.NamedType); ok && nt.Module == "" && nt.Name == "Slice" {
			return e.goTypeAST(t.Elem) // a reference to a Slice is the slice itself (Go slices alias)
		}
		return &goast.StarExpr{X: e.goTypeAST(t.Elem)}
	case *ast.FnType:
		params := &goast.FieldList{}
		for _, p := range t.Params {
			params.List = append(params.List, &goast.Field{Type: e.goTypeAST(p)})
		}
		return &goast.FuncType{Params: params, Results: results(e.goTypeAST(t.Result))}
	default:
		return ident("any")
	}
}

// reiStringValue decodes a rei string literal's source text (quotes included) to
// the actual string it denotes. A raw string (r"…" / r#"…"#) takes its body
// verbatim; an interpreted string ("…") processes rei's escapes, including the
// Rust-style \u{HEX} code-point escape that Go does not understand. The lexer has
// already validated the literal's shape, so the bounds here are safe; an
// unrecognized escape is passed through as its literal character.
func reiStringValue(lit string) string {
	if strings.HasPrefix(lit, "r") {
		hashes := 0
		for 1+hashes < len(lit) && lit[1+hashes] == '#' {
			hashes++
		}
		return lit[2+hashes : len(lit)-1-hashes] // between the opening " and its closer
	}
	body := lit[1 : len(lit)-1] // strip the surrounding quotes
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '0':
			b.WriteByte(0)
		case 'u': // \u{HEX} — body[i+1] is '{', then hex digits, then '}'
			j := i + 2
			for j < len(body) && body[j] != '}' {
				j++
			}
			if cp, err := strconv.ParseInt(body[i+2:j], 16, 32); err == nil {
				b.WriteRune(rune(cp))
			}
			i = j
		default: // \\ \" \' and any other escaped char: keep the character itself
			b.WriteByte(body[i])
		}
	}
	return b.String()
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
		// Decode the rei literal to its value, then re-quote for Go. rei and Go
		// share the common escapes (\n \t \\ \"), but raw strings (r"…" / r#"…"#)
		// and the \u{…} code-point escape have no Go spelling, so emitting l.Lit
		// verbatim would produce invalid Go. strconv.Quote re-encodes canonically.
		return strLit(reiStringValue(l.Lit))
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
