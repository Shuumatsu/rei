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

type emitter struct {
	info           *sema.Info
	imports        map[string]bool
	fns            map[string]*ast.FnDecl    // for resolving function references
	variants       map[string]*ast.Variant   // "ADT.Variant" -> variant (field names/order)
	adtVariants    map[string][]*ast.Variant // ADT name -> variants in declaration order
	eqTypes        map[string]bool           // declared type name -> has derived Eq method
	typeParamNames map[string][]string       // type name -> its parameter names
	interfaces     map[string]bool           // declared interface names (for bound -> Go constraint)
	methodsOf      map[string][]*ast.Method  // type name -> methods defined on it (its impl blocks)
	foreignImport  map[string]string         // imported rei module's Go pkg name -> import path
	tmp            int                       // counter for generated temporaries
	scopes         []map[string]string       // shadow-renaming scope stack (DYNAMICS.md §5)
	shadowN        int
	place          placement // where a tail value goes (default: return)

	// Runtime usage tracking, to emit only the prelude the program needs.
	usedOption    bool
	usedResult    bool
	usedShow      bool // the program uses debug.print/printf, so emit reiShow
	usedTuples    map[int]bool
	usedModuleF   map[string]bool // "option.then", "list.map", …
	usedFFIOption bool            // FFI *T → Option<&T> nil-safety helper
	usedFFIOptErr bool            // FFI error → Option<Error> nil-safety helper
	usedFFITuple  map[int]bool    // FFI multi-return → tuple shim helper, by arity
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
		eqTypes:        map[string]bool{},
		typeParamNames: map[string][]string{},
		interfaces:     map[string]bool{"Error": true}, // prelude Error -> Go `error`
		methodsOf:      map[string][]*ast.Method{},
		foreignImport:  map[string]string{},
		usedTuples:     map[int]bool{},
		usedFFITuple:   map[int]bool{},
		usedModuleF:    map[string]bool{},
	}
	// Built-in ADT variants, so constructor/match codegen resolves Option/Result.
	// Positional single-payload variants: their Go struct field is F0 (see
	// variantFieldName), matching the migrated stdlib Option/Result declarations.
	e.variants["Option.Some"] = &ast.Variant{Name: "Some", Fields: []*ast.Field{{}}}
	e.variants["Option.None"] = &ast.Variant{Name: "None"}
	e.variants["Result.Ok"] = &ast.Variant{Name: "Ok", Fields: []*ast.Field{{}}}
	e.variants["Result.Err"] = &ast.Variant{Name: "Err", Fields: []*ast.Field{{}}}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.FnDecl:
			e.fns[d.Name] = d
		case *ast.TypeDecl:
			e.typeParamNames[d.Name] = d.Params
			if derives(d, "Eq") {
				e.eqTypes[d.Name] = true
			}
			if sum, ok := d.Body.(*ast.SumBody); ok {
				e.adtVariants[d.Name] = sum.Variants
				for _, v := range sum.Variants {
					e.variants[d.Name+"."+v.Name] = v
				}
			}
		case *ast.InterfaceDecl:
			e.interfaces[d.Name] = true
		case *ast.ImplDecl:
			e.methodsOf[d.Type.Name] = append(e.methodsOf[d.Type.Name], d.Methods...)
		}
	}
	// Imported rei modules: register their exported types under Go-qualified
	// names (e.g. "geom.Shape") so cross-module construction and matching resolve
	// variant/field names, and record each module's import path so a qualified
	// reference can pull in its package on demand.
	// Imported Go types: record each one's package so a qualified reference
	// (`pkg.T`) pulls in its import on demand (noteForeign).
	for _, ft := range info.ForeignTypes {
		e.foreignImport[ft.PkgName] = ft.ImportPath
	}
	for _, mod := range info.ReiTypeModules {
		e.foreignImport[mod.GoPkgName] = mod.GoImportPath
		for _, t := range mod.CodegenTypes() {
			q := mod.GoPkgName + "." + t.Name
			if t.Derives["Eq"] {
				e.eqTypes[q] = true
			}
			if !t.IsSum {
				continue
			}
			// Register the imported sum type's variants under its Go-qualified name so
			// cross-module construction and matching resolve labels/arity. (Type-param
			// names are read only for local impl owners, so they need no entry here.)
			vs := make([]*ast.Variant, len(t.Variants))
			for i, cv := range t.Variants {
				v := &ast.Variant{Name: cv.Name, IsRecord: cv.IsRecord}
				for _, fn := range cv.FieldNames {
					v.Fields = append(v.Fields, &ast.Field{Name: fn})
				}
				vs[i] = v
				e.variants[q+"."+cv.Name] = v
			}
			e.adtVariants[q] = vs
		}
	}
	return e
}

func derives(td *ast.TypeDecl, cap string) bool {
	for _, d := range td.Derives {
		if d == cap {
			return true
		}
	}
	return false
}

// EmitPackage is Emit with an explicit Go package name. The project builder uses
// it so each rei module emits its own Go package (named after the module) while
// the entry module stays `package main`.
func EmitPackage(file string, m *ast.Module, info *sema.Info, pkgName string) (code string, err error) {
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
	e := newEmitter(m, info)

	var decls []goast.Decl
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			decls = append(decls, e.typeDecl(d)...)
		case *ast.UsingDecl:
			decls = append(decls, e.usingDecl(d))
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
			fields.List = append(fields.List, field(exported(f.Name), e.goTypeAST(f.Type)))
		}
		decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name:       ident(td.Name),
			TypeParams: e.boundedTypeParams(td.Name, td.Params),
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

// usingDecl emits a transparent type alias `using Name<ā> = T` as a Go type alias
// `type Name[Ā any] = T` (the `=` form, so Name and T are identical in Go too;
// generic aliases require Go 1.24+). The checker has already substituted the alias
// away in value positions; this keeps the name available where the surface type
// is printed.
func (e *emitter) usingDecl(u *ast.UsingDecl) goast.Decl {
	return &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(u.Name),
		TypeParams: typeParamClause(u.Params),
		Assign:     1, // non-zero Pos selects the `type X = T` alias form
		Type:       e.goTypeAST(u.Type),
	}}}
}

// interfaceDecl emits a Go interface; a rei `fn m(self,…) -> r` becomes the Go
// method `M(…) r` (the self receiver is implicit in Go interfaces).
func (e *emitter) interfaceDecl(id *ast.InterfaceDecl) goast.Decl {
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
			fd.Type.Results = results(e.goTypeAST(m.Result))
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
			Type: &goast.FuncType{TypeParams: e.boundedTypeParams(owner, params), Params: sharedParams},
			Body: &goast.BlockStmt{List: e.blockAST(m.Body, m.Result)},
		}
		if !isUnitType(m.Result) {
			sharedFn.Type.Results = results(e.goTypeAST(m.Result))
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
				fd.Type.Results = results(e.goTypeAST(m.Result))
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
		fl.List = append(fl.List, field(goSafe(p.Name), e.goTypeAST(p.Type)))
	}
	return fl
}

// methodSigField renders a method's signature as a Go interface-method field
// (name plus parameter and result types, no receiver). The signature matches the
// method emitted on the concrete type, so the type satisfies the interface
// structurally. Used to list an ADT's own methods in its sealed interface.
func (e *emitter) methodSigField(m *ast.Method) *goast.Field {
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
			// The tail goes through tailStmt so a match/if/block body lowers straight
			// into the method's `return` rather than an IIFE (REVIEW.md codegen L5).
			// The return-vs-bare decision is driven by the *surface* result type
			// (always present), not the tail expression's checked type, which may be
			// absent for a cross-module value (e.g. a foreign record literal).
			out = append(out, e.tailStmtForResult(s.(*ast.ExprStmt).X, result)...)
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
func (e *emitter) tailStmtForResult(x ast.Expr, result ast.Type) []goast.Stmt {
	if isUnitType(result) {
		return e.tailStmt(x, nil)
	}
	if t := e.info.Types[x]; t != nil {
		return e.tailStmt(x, t)
	}
	// Non-Unit result with no checked type: it is a value, so return it directly.
	// (A bare match/if/block here would have a checked type; this path is reached
	// only by plain value expressions such as a cross-module record literal.)
	return []goast.Stmt{e.placeValue(e.expr(x))}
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
	// An ADT is a Go interface, which cannot be a method receiver — the derived
	// methods live on each variant struct instead (the param/result types that
	// name the owner use the ADT interface).
	if sum, ok := td.Body.(*ast.SumBody); ok {
		return e.deriveMethodsADT(td, sum)
	}
	recv := func() *goast.FieldList {
		return &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(td.Name), typeParamArgs(td.Params)))}}
	}
	recvT := func() goast.Expr { return instantiate(ident(td.Name), typeParamArgs(td.Params)) }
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
func (e *emitter) deriveMethodsADT(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	ifaceT := func() goast.Expr { return instantiate(ident(td.Name), typeParamArgs(td.Params)) }
	recvOf := func(structName string) *goast.FieldList {
		return &goast.FieldList{List: []*goast.Field{field("self", instantiate(ident(structName), typeParamArgs(td.Params)))}}
	}
	var decls []goast.Decl
	for _, d := range td.Derives {
		for _, v := range sum.Variants {
			structName := td.Name + v.Name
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

// foreignMethod returns the surfaced signature of an imported Go method when x is
// a call on a foreign-typed receiver (looking through a reference), else nil.
func (e *emitter) foreignMethod(x *ast.MethodCall) *ffi.FnSig {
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
func (e *emitter) adtDecl(td *ast.TypeDecl, sum *ast.SumBody) []goast.Decl {
	var decls []goast.Decl
	// The ADT's interface lists the signatures of the methods defined on it
	// (DYNAMICS.md §3); by Go's structural rule an ADT value then satisfies any
	// interface those methods cover. Each variant carries the same methods via a
	// thin delegator (emitted in implDeclADT).
	methods := &goast.FieldList{List: []*goast.Field{
		{Names: []*goast.Ident{ident("is" + td.Name)}, Type: &goast.FuncType{Params: &goast.FieldList{}}},
	}}
	for _, m := range e.methodsOf[td.Name] {
		methods.List = append(methods.List, e.methodSigField(m))
	}
	if derives(td, "Eq") {
		methods.List = append(methods.List, field("Eq", &goast.FuncType{
			Params:  &goast.FieldList{List: []*goast.Field{field("o", instantiate(ident(td.Name), typeParamArgs(td.Params)))}},
			Results: results(ident("bool")),
		}))
	}
	decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name:       ident(td.Name),
		TypeParams: e.boundedTypeParams(td.Name, td.Params),
		Type:       &goast.InterfaceType{Methods: methods},
	}}})
	for _, v := range sum.Variants {
		structName := td.Name + v.Name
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
// Hash become `comparable`; Ord becomes `cmp.Ordered`; a user interface used as a
// bound becomes that Go interface (so a method call on the bounded parameter is a
// real Go method call). Show/Clone need no constraint — they dispatch via the
// runtime reflection helpers — so a bound consisting only of those yields `any`.
func (e *emitter) goConstraint(caps []*types.Con) goast.Expr {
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
func (e *emitter) goConstraintIface(cap *types.Con) goast.Expr {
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
func (e *emitter) boundedTypeParams(typeName string, params []string) *goast.FieldList {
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

// place emits a single already-built Go value into the current tail context.
func (e *emitter) placeValue(v goast.Expr) goast.Stmt {
	switch {
	case e.place.assignTo != "":
		return &goast.AssignStmt{Lhs: []goast.Expr{ident(e.place.assignTo)}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{v}}
	case e.place.bare:
		return &goast.ExprStmt{X: v}
	default:
		return ret(v)
	}
}

// withPlace runs f with the tail placement temporarily set to p, restoring the
// previous placement afterward. The emitter is single-threaded per function body,
// so a save/restore field is safe and avoids threading the placement through
// every statement-emitter signature.
func (e *emitter) withPlace(p placement, f func() []goast.Stmt) []goast.Stmt {
	saved := e.place
	e.place = p
	defer func() { e.place = saved }()
	return f()
}

// tailStmt emits a trailing value position. A `match`/`if`/block is lowered
// directly into the current placement (no IIFE) so its arms `return`/assign in
// place; any other expression is emitted as a value and routed through the
// current placement. A Unit context emits a bare expression statement.
//
// The if-chain match form (guards, list/nested patterns) terminates each matched
// arm with a bare `return` to break out of the chain, which is only correct in a
// `return` placement; in an assign/bare placement such a match keeps the IIFE.
func (e *emitter) tailStmt(x ast.Expr, expected types.Type) []goast.Stmt {
	switch x := x.(type) {
	case *ast.MatchExpr:
		if e.place.isReturn() || !matchNeedsIfChain(x) {
			return e.switchStmts(x, expected)
		}
	case *ast.IfExpr:
		return e.ifStmts(x, expected)
	case *ast.Block:
		// A rei block is its own scope; wrap the inlined statements in a Go block
		// (when they declare names) so a block-local binder cannot collide with a
		// parameter/outer binding of the same name.
		inner := e.block(x, expected)
		if len(inner) == 0 {
			return nil
		}
		return []goast.Stmt{blockIfBinds(inner)}
	}
	if e.place.assignTo == "" && (types.IsUnit(expected) || expected == nil) {
		if isUnitLiteral(x) {
			return nil // Unit context: a bare `()` produces no statement
		}
		return []goast.Stmt{&goast.ExprStmt{X: e.expr(x)}}
	}
	return []goast.Stmt{e.placeValue(e.expr(x))}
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
	case *ast.IfExpr, *ast.Block:
		return x
	}
	return nil
}

// useStmt emits a `use`. The recognized Result/Option combinators become an
// early return (DYNAMICS.md §5); any other callback uses the general desugaring
// (a trailing closure), which is semantically identical (DYNAMICS.md §8.4).
func (e *emitter) useStmt(u *ast.UseStmt, expected types.Type) []goast.Stmt {
	info := e.info.Uses[u]
	if info == nil {
		panic(unsupportedErr("internal: unresolved use binding"))
	}
	if info.Module != "" {
		return e.useEarlyReturn(info, expected)
	}
	return e.tailStmt(info.Call, expected)
}

// letDecl emits a `let` binding. A numeric annotation pins the Go width:
// `let n: Int64 = 5` must become `var n int64 = 5`, since `n := 5` would let Go
// default the untyped constant to `int`. Other annotations don't change the
// inferred Go type, so they stay an idiomatic `:=`.
func (e *emitter) letDecl(goName string, s *ast.LetStmt, rhs goast.Expr) goast.Stmt {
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
func (e *emitter) isGoInterfaceAnnot(t ast.Type) bool {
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
func (e *emitter) stmt(s ast.Stmt, rest []ast.Stmt) []goast.Stmt {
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
					out = append(out, e.withPlace(placement{assignTo: goName}, func() []goast.Stmt {
						return e.tailStmt(ctrl, rt)
					})...)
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
				return e.withPlace(placement{bare: true}, func() []goast.Stmt { return e.switchStmts(x, e.info.Types[x]) })
			}
		case *ast.IfExpr:
			return e.withPlace(placement{bare: true}, func() []goast.Stmt { return e.ifStmts(x, e.info.Types[x]) })
		case *ast.Block:
			return e.withPlace(placement{bare: true}, func() []goast.Stmt { return e.block(x, e.info.Types[x]) })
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
	case *ast.Downcast:
		return e.downcast(x)
	case *ast.Binary:
		return e.binary(x)
	case *ast.Unary:
		return unaryExpr(x.Op, e.expr(x.X))
	case *ast.Call:
		return e.callExpr(x)
	case *ast.FieldAccess:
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
		panic(unsupportedErr("internal: unexpected expression %T", x))
	}
}

func (e *emitter) binary(x *ast.Binary) goast.Expr {
	left := e.expr(x.Left)
	right := e.expr(x.Right)
	if (x.Op == token.EQ || x.Op == token.NEQ) && e.hasDerivedEq(e.info.Types[x.Left]) {
		eq := call(sel(binaryOperand(left), "Eq"), right)
		if x.Op == token.NEQ {
			return &goast.UnaryExpr{Op: gotoken.NOT, X: eq}
		}
		return eq
	}
	return binaryExpr(x.Op, left, right)
}

func (e *emitter) hasDerivedEq(t types.Type) bool {
	con, ok := types.Force(t).(*types.Con)
	return ok && e.eqTypes[con.Name]
}

// recordLit emits `D[args]{ Field: v, … }` (DYNAMICS.md §3); type arguments come
// from the type the checker inferred for the literal.
func (e *emitter) recordLit(x *ast.RecordLit) goast.Expr {
	var base goast.Expr = ident(x.Type.Name)
	if x.Type.Module != "" {
		if mod := e.info.ReiModules[x.Type.Module]; mod != nil {
			e.imports[mod.GoImportPath] = true
			base = qualified(mod.GoPkgName, x.Type.Name)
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
	for _, v := range slices.Backward(e.scopes) {
		if g, ok := v[name]; ok {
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

// builtinCall maps the minimal prelude built-ins to Go. print_int/print_string
// are program *output* (stdout), so they render through Go's fmt.Println — a
// passthrough that prints an Int as `42` and a String as `hello`. This is
// deliberately NOT reiShow (the rei-flavored renderer behind debug.print, which
// quotes strings and writes to stderr): the two serve different purposes
// (program output vs. debug trace), so they keep their own rendering paths
// (REVIEW.md sema L3).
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

func (e *emitter) goType(t types.Type) goast.Expr {
	switch t := types.Force(t).(type) {
	case *types.Con:
		if g, ok := goScalar(t.Name); ok {
			return g
		}
		switch t.Name {
		case "List":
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
// and method signatures where the checker's resolved type is not threaded
// through. A type-level reference to Option/Result is enough to require its
// runtime alias+import, even when no constructor is used (so a field typed
// `Option<T>` compiles on its own).
func (e *emitter) goTypeAST(t ast.Type) goast.Expr {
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
		case "List":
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
		if t.Module != "" {
			base = qualified(t.Module, t.Name)
		} else {
			base = ident(t.Name)
		}
		return instantiate(base, args)
	case *ast.VarType:
		return ident(exported(t.Name))
	case *ast.RefType:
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
