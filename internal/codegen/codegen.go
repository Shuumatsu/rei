// Package codegen translates checked rei (the decorated surface AST plus
// sema.Info) into Go source text, which the driver then runs through
// go/format.Source (DYNAMICS.md). Emitting text — rather than building a go/ast —
// is what lets us interleave `//line file.rei:NN:CC` directives so Go compiler
// errors and panics map back to rei source positions (DYNAMICS.md §7).
//
// M3 covers functions over base types: blocks via result-placement (§4), `let`,
// fully-parenthesized operators (rei's precedence table differs from Go's, so we
// parenthesize to preserve meaning), and a temporary print built-in. Records,
// ADTs, generics, tuples, references, and `use` arrive in later milestones.
package codegen

import (
	"fmt"
	"go/format"
	"strconv"
	"strings"
	"unicode"

	"rei/internal/ast"
	"rei/internal/sema"
	"rei/internal/types"
)

type emitter struct {
	info           *sema.Info
	file           string
	b              strings.Builder
	imports        map[string]bool
	fns            map[string]*ast.FnDecl    // for resolving function references
	variants       map[string]*ast.Variant   // "ADT.Variant" -> variant (field names/order)
	adtVariants    map[string][]*ast.Variant // ADT name -> variants in declaration order
	typeParamNames map[string][]string       // type name -> its parameter names
	implements     map[string][]string       // type name -> interfaces it implements
	foreignImport  map[string]string         // imported rei module's Go pkg name -> import path
	indent         int
	manglePrefix   string              // when set, top-level fn names become manglePrefix+name (prelude runtime)
	noLines        bool                // suppress //line directives (for generated prelude pieces)
	tmp            int                 // counter for generated temporaries
	scopes         []map[string]string // shadow-renaming scope stack (DYNAMICS.md §5)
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
// the error so the caller can show what was generated.
func Emit(file string, m *ast.Module, info *sema.Info) (string, error) {
	return EmitPackage(file, m, info, packageName(m))
}

// newEmitter builds an emitter for module m, registering its declarations (and
// any imported rei modules' exported types) so constructor/match/field codegen
// can resolve names. It does not emit anything yet.
func newEmitter(file string, m *ast.Module, info *sema.Info) *emitter {
	e := &emitter{
		info:           info,
		file:           file,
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
	e := newEmitter(file, m, info)

	var body strings.Builder
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			e.typeDecl(d)
		case *ast.InterfaceDecl:
			e.interfaceDecl(d)
		case *ast.ImplDecl:
			e.implDecl(d)
		case *ast.FnDecl:
			e.fn(d)
		}
	}
	body.WriteString(e.b.String())

	runtime := e.runtime() // computes usage; must run before assembling

	var out strings.Builder
	fmt.Fprintf(&out, "package %s\n\n", pkgName)
	if len(e.imports) > 0 {
		out.WriteString("import (\n")
		for imp := range e.imports {
			fmt.Fprintf(&out, "\t%q\n", imp)
		}
		out.WriteString(")\n\n")
	}
	out.WriteString(runtime)
	out.WriteString(body.String())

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

func (e *emitter) w(s string) { e.b.WriteString(s) }

func (e *emitter) line(s string) {
	e.b.WriteString(strings.Repeat("\t", e.indent))
	e.b.WriteString(s)
	e.b.WriteByte('\n')
}

// lineDirective emits a //line comment mapping the next emitted line back to the
// rei source position (DYNAMICS.md §7).
func (e *emitter) lineDirective(n ast.Node) {
	if e.noLines {
		return
	}
	start, _ := n.Span()
	fmt.Fprintf(&e.b, "//line %s:%d:%d\n", e.file, start.Line, start.Col)
}

// typeDecl emits a record type as a Go struct (DYNAMICS.md §3). ADTs and aliases
// are handled in their milestones.
func (e *emitter) typeDecl(td *ast.TypeDecl) {
	switch body := td.Body.(type) {
	case *ast.RecordBody:
		e.lineDirective(td)
		e.w("type " + td.Name + typeParamClause(td.Params) + " struct {\n")
		e.indent++
		for _, f := range body.Fields {
			e.line(exported(f.Name) + " " + goTypeAST(f.Type))
		}
		e.indent--
		e.w("}\n\n")
	case *ast.SumBody:
		e.adtDecl(td, body)
	}
	if len(td.Derives) > 0 {
		e.deriveMethods(td)
	}
}

// interfaceDecl emits a Go interface; a rei `fn m(self,…) -> r` becomes the Go
// method `M(…) r` (the self receiver is implicit in Go interfaces).
func (e *emitter) interfaceDecl(id *ast.InterfaceDecl) {
	e.lineDirective(id)
	e.w("type " + id.Name + typeParamClause(id.Params) + " interface {\n")
	e.indent++
	for _, ms := range id.Methods {
		params := make([]string, len(ms.Params))
		for i, p := range ms.Params {
			params[i] = goTypeAST(p.Type)
		}
		ret := goTypeAST(ms.Result)
		line := exported(ms.Name) + "(" + strings.Join(params, ", ") + ")"
		if !isUnitType(ms.Result) {
			line += " " + ret
		}
		e.line(line)
	}
	e.indent--
	e.w("}\n\n")
}

// implDecl emits an impl block's methods. For a record the methods attach
// directly to the struct. For an ADT — which is a Go interface that cannot carry
// methods — each method becomes a shared function plus a thin per-variant method
// that delegates to it, so every variant satisfies the implemented interface.
func (e *emitter) implDecl(id *ast.ImplDecl) {
	owner := id.Type.Name
	if e.isADTName(owner) {
		e.implDeclADT(id, owner)
		return
	}
	clause := typeParamClause(e.typeParamNames[owner])
	args := typeParamArgs(e.typeParamNames[owner])
	for _, m := range id.Methods {
		e.pushScope()
		e.declare("self")
		for _, p := range m.Params {
			e.declare(p.Name)
		}
		e.lineDirective(m)
		recv := "self " + recvGoType(m.Recv, owner+args)
		sig := "func (" + recv + ") " + clause + exported(m.Name) + "(" + e.methodParams(m) + ")"
		if !isUnitType(m.Result) {
			sig += " " + goTypeAST(m.Result)
		}
		e.w(sig + " {\n")
		e.indent++
		e.blockAST(m.Body, m.Result)
		e.indent--
		e.w("}\n\n")
		e.popScope()
	}
}

func (e *emitter) implDeclADT(id *ast.ImplDecl, owner string) {
	clause := typeParamClause(e.typeParamNames[owner])
	args := typeParamArgs(e.typeParamNames[owner])
	for _, m := range id.Methods {
		shared := "reimethod_" + owner + "_" + m.Name
		ret := ""
		if !isUnitType(m.Result) {
			ret = " " + goTypeAST(m.Result)
		}
		// Shared body: self is the ADT interface value.
		e.lineDirective(m)
		selfParam := "self " + owner + args
		params := selfParam
		if mp := e.methodParams(m); mp != "" {
			params += ", " + mp
		}
		e.w("func " + shared + clause + "(" + params + ")" + ret + " {\n")
		e.indent++
		e.pushScope()
		e.declare("self")
		for _, p := range m.Params {
			e.declare(p.Name)
		}
		e.blockAST(m.Body, m.Result)
		e.popScope()
		e.indent--
		e.w("}\n")
		// Per-variant delegating methods (sorted for deterministic output).
		for _, v := range e.ownerVariants(owner) {
			fwd := make([]string, len(m.Params))
			for i, p := range m.Params {
				fwd[i] = goSafe(p.Name)
			}
			callArgs := "self"
			if len(fwd) > 0 {
				callArgs += ", " + strings.Join(fwd, ", ")
			}
			e.w("func (self " + owner + v.Name + args + ") " + clause + exported(m.Name) + "(" + e.methodParams(m) + ")" + ret + " {\n")
			e.indent++
			if ret == "" {
				e.line(shared + argList(args) + "(" + callArgs + ")")
			} else {
				e.line("return " + shared + argList(args) + "(" + callArgs + ")")
			}
			e.indent--
			e.w("}\n")
		}
		e.w("\n")
	}
}

func (e *emitter) methodParams(m *ast.Method) string {
	params := make([]string, len(m.Params))
	for i, p := range m.Params {
		params[i] = goSafe(p.Name) + " " + goTypeAST(p.Type)
	}
	return strings.Join(params, ", ")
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

// argList turns a type-parameter args clause `[A, B]` into the form used when
// calling a generic function (identical here, but kept explicit for clarity).
func argList(args string) string { return args }

// recvGoType renders a method receiver type: a value receiver for `self`, a
// pointer for `&self`/`&mut self` (the read/write distinction is erased).
func recvGoType(r ast.Receiver, owner string) string {
	switch r {
	case ast.RecvRef, ast.RecvRefMut:
		return "*" + owner
	default:
		return owner
	}
}

// blockAST emits a method/function body block using the declared (surface) result
// type, since impl methods are not in info.FnScheme.
// blockAST emits a method body (the caller owns the param+body scope), using the
// declared surface result type since impl methods are not in info.FnScheme.
func (e *emitter) blockAST(b *ast.Block, result ast.Type) {
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	for i, s := range b.Stmts {
		if i == last && hasValue {
			x := s.(*ast.ExprStmt).X
			if isUnitType(result) {
				e.line(e.expr(x))
			} else {
				e.line("return " + e.expr(x))
			}
			continue
		}
		e.stmt(s, b.Stmts[i+1:])
	}
}

func isUnitType(t ast.Type) bool {
	n, ok := t.(*ast.NamedType)
	return ok && n.Module == "" && len(n.Args) == 0 && n.Name == "Unit"
}

// deriveMethods emits Go methods for a type's derive(...) clause. Show, Eq, and
// Clone need generated bodies; Comparable/Ord/Hash are satisfied by Go's native
// comparability/ordering and only contribute capabilities (handled in the
// checker), so they need no method here.
func (e *emitter) deriveMethods(td *ast.TypeDecl) {
	clause := typeParamClause(td.Params)
	args := typeParamArgs(td.Params)
	recv := td.Name + args
	for _, d := range td.Derives {
		switch d {
		case "Show":
			e.imports["fmt"] = true
			e.w("func (self " + recv + ") " + clause + "Show() string { return fmt.Sprintf(\"%v\", self) }\n\n")
		case "Eq":
			e.imports["reflect"] = true
			e.w("func (self " + recv + ") " + clause + "Eq(o " + recv + ") bool { return reflect.DeepEqual(self, o) }\n\n")
		case "Clone":
			e.w("func (self " + recv + ") " + clause + "Clone() " + recv + " { return self }\n\n")
		}
	}
}

// methodCall emits `recv.M(args)`; Go auto-addresses an addressable receiver for
// pointer-receiver methods, so the auto-&/&mut of STATICS.md §10 needs no
// explicit wrapping here.
func (e *emitter) methodCall(x *ast.MethodCall) string {
	if id, ok := x.Recv.(*ast.Ident); ok {
		if id.Name == "debug" {
			return e.debugCall(x)
		}
		if isPreludeModuleName(id.Name) {
			return e.moduleCall(id.Name, x)
		}
		if mod := e.info.ReiModules[id.Name]; mod != nil {
			e.imports[mod.GoImportPath] = true
			args := make([]string, len(x.Args))
			for i, a := range x.Args {
				args[i] = e.expr(a)
			}
			return mod.GoPkgName + "." + exported(x.Name) + "(" + strings.Join(args, ", ") + ")"
		}
		if pkg := e.info.FFI[id.Name]; pkg != nil {
			return e.ffiCall(pkg, x)
		}
	}
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		args[i] = e.expr(a)
	}
	return e.expr(x.Recv) + "." + exported(x.Name) + "(" + strings.Join(args, ", ") + ")"
}

// adtDecl emits a sealed interface plus one struct per variant (DYNAMICS.md §3).
// The unexported isD() marker makes the variant set closed, which is what the
// match-totality theorem relies on.
func (e *emitter) adtDecl(td *ast.TypeDecl, sum *ast.SumBody) {
	clause := typeParamClause(td.Params)
	args := typeParamArgs(td.Params)
	e.lineDirective(td)
	// The ADT's interface embeds every interface implemented for it, so an ADT
	// value is usable where those interfaces are expected (DYNAMICS.md §3).
	embeds := "is" + td.Name + "()"
	for _, iface := range e.implements[td.Name] {
		embeds += "; " + iface
	}
	e.w("type " + td.Name + clause + " interface { " + embeds + " }\n\n")
	for _, v := range sum.Variants {
		struct_ := td.Name + v.Name
		e.w("type " + struct_ + clause + " struct {\n")
		e.indent++
		for _, f := range v.Fields {
			e.line(exported(f.Name) + " " + goTypeAST(f.Type))
		}
		e.indent--
		e.w("}\n")
		// The receiver mentions the type parameters so the method is on the
		// generic struct.
		e.w("func (" + struct_ + args + ") is" + td.Name + "() {}\n\n")
	}
}

// typeParamArgs renders `[A, B]` (the instantiation of a generic type's own
// parameters, used on method receivers).
func typeParamArgs(params []string) string {
	if len(params) == 0 {
		return ""
	}
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = exported(p)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// typeParams renders a function's Go type-parameter clause from its scheme,
// mapping rei capability bounds to Go constraints (DYNAMICS.md §2). Returns ""
// for a monomorphic function.
func (e *emitter) typeParams(sch *types.Scheme) string {
	if len(sch.Vars) == 0 {
		return ""
	}
	parts := make([]string, len(sch.Vars))
	for i, v := range sch.Vars {
		parts[i] = exported(v.Name) + " " + e.goConstraint(sch.Bounds[v])
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// goConstraint maps a set of rei capabilities to a Go constraint. Comparable/Eq/
// Hash become `comparable`; Ord becomes `cmp.Ordered`; richer interface-backed
// capabilities (Show, Clone, user interfaces) are refined in M8.
func (e *emitter) goConstraint(caps []string) string {
	if len(caps) == 0 {
		return "any"
	}
	var terms []string
	seen := map[string]bool{}
	addTerm := func(s string) {
		if !seen[s] {
			seen[s] = true
			terms = append(terms, s)
		}
	}
	for _, cap := range caps {
		switch cap {
		case "Ord":
			e.imports["cmp"] = true
			addTerm("cmp.Ordered")
		case "Comparable", "Eq", "Hash":
			addTerm("comparable")
		}
	}
	switch len(terms) {
	case 0:
		return "any"
	case 1:
		return terms[0]
	default:
		return "interface { " + strings.Join(terms, "; ") + " }"
	}
}

// typeParamClause renders `[A any, B any]` for a record/ADT's parameters.
func typeParamClause(params []string) string {
	if len(params) == 0 {
		return ""
	}
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = exported(p) + " any"
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (e *emitter) fn(fn *ast.FnDecl) {
	e.lineDirective(fn)
	sch := e.info.FnScheme[fn.Name]
	result := sch.Type.(*types.Fn)

	e.pushScope()
	defer e.popScope()
	params := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = e.declare(p.Name) + " " + e.goType(result.Params[i])
	}
	ret := e.goType(result.Result)
	if types.IsUnit(result.Result) {
		ret = ""
	}
	sig := fmt.Sprintf("func %s%s(%s)", e.fnName(fn), e.typeParams(sch), strings.Join(params, ", "))
	if ret != "" {
		sig += " " + ret
	}
	e.w(sig + " {\n")
	e.indent++
	e.blockStmts(fn.Body, result.Result) // body shares the parameter scope
	e.indent--
	e.w("}\n\n")
}

// block emits a block by result-placement (DYNAMICS.md §4): every statement but
// the trailing expression is a Go statement; the trailing expression becomes a
// `return` (or a bare statement when the function returns Unit).
// block emits a nested block, which is its own Go scope.
func (e *emitter) block(b *ast.Block, expected types.Type) {
	e.pushScope()
	defer e.popScope()
	e.blockStmts(b, expected)
}

// blockStmts emits a block's statements without opening a new scope — used for a
// function/method body, which in Go shares the parameters' scope.
func (e *emitter) blockStmts(b *ast.Block, expected types.Type) {
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	for i, s := range b.Stmts {
		if u, ok := s.(*ast.UseStmt); ok {
			e.useStmt(u, expected)
			return // the use (and its continuation) is the block's tail
		}
		if i == last && hasValue {
			x := s.(*ast.ExprStmt).X
			if types.IsUnit(expected) {
				e.line(e.expr(x))
			} else {
				e.line("return " + e.expr(x))
			}
			continue
		}
		e.stmt(s, b.Stmts[i+1:])
	}
}

// useStmt emits a `use`. The recognized Result/Option combinators become an
// early return (DYNAMICS.md §5); any other callback uses the general desugaring
// (a trailing closure), which is semantically identical (DYNAMICS.md §8.4).
func (e *emitter) useStmt(u *ast.UseStmt, expected types.Type) {
	info := e.info.Uses[u]
	if info == nil {
		e.line("// use: unresolved")
		return
	}
	if info.Module != "" {
		e.useEarlyReturn(info, expected)
		return
	}
	if types.IsUnit(expected) {
		e.line(e.expr(info.Call))
	} else {
		e.line("return " + e.expr(info.Call))
	}
}

// stmt emits one statement; rest is the statements that follow it in the block,
// used to detect (and discard) unused `let` bindings, which Go rejects.
func (e *emitter) stmt(s ast.Stmt, rest []ast.Stmt) {
	switch s := s.(type) {
	case *ast.LetStmt:
		switch p := s.Pat.(type) {
		case *ast.BindPat:
			rhs := e.expr(s.Init)       // evaluate before declaring, so a shadowing
			goName := e.declare(p.Name) // RHS reference resolves to the old binding
			e.line(goName + " := " + rhs)
			if !mentionsAny(p.Name, rest) {
				e.line("_ = " + goName) // rei allows unused bindings; Go does not
			}
		case *ast.WildcardPat:
			e.line("_ = " + e.expr(s.Init))
		case *ast.TuplePat:
			tmp := e.freshTmp()
			e.line(tmp + " := " + e.expr(s.Init))
			e.bindTuplePat(p, tmp)
		default:
			e.line("/* unsupported let pattern */")
		}
	case *ast.ExprStmt:
		e.line(e.expr(s.X))
	case *ast.AssignStmt:
		e.line(e.expr(s.LValue) + " " + s.Op.String() + " " + e.expr(s.Value))
	default:
		e.line("/* unsupported statement */")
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

func (e *emitter) expr(x ast.Expr) string {
	switch x := x.(type) {
	case *ast.Literal:
		return literalGo(x)
	case *ast.Ident:
		return e.ident(x.Name)
	case *ast.Paren:
		return e.expr(x.X)
	case *ast.Ascription:
		return e.expr(x.X)
	case *ast.Binary:
		return "(" + e.expr(x.Left) + " " + x.Op.String() + " " + e.expr(x.Right) + ")"
	case *ast.Unary:
		op := x.Op.String()
		return "(" + op + e.expr(x.X) + ")"
	case *ast.Call:
		return e.call(x)
	case *ast.FieldAccess:
		return e.expr(x.Recv) + "." + exported(x.Name)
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
		return e.expr(x.Recv) + ".F" + strconv.Itoa(x.Index)
	case *ast.ListLit:
		return e.listLit(x)
	case *ast.Index:
		return e.expr(x.Recv) + "[" + e.expr(x.Index) + "]"
	case *ast.Block:
		return e.blockValue(x)
	default:
		return "/* unsupported expr */"
	}
}

// recordLit emits `D[args]{ Field: v, … }` (DYNAMICS.md §3); type arguments come
// from the type the checker inferred for the literal.
func (e *emitter) recordLit(x *ast.RecordLit) string {
	var sb strings.Builder
	sb.WriteString(x.Type.Name)
	sb.WriteString(e.typeArgsOf(x))
	sb.WriteByte('{')
	for i, fi := range x.Fields {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(exported(fi.Name) + ": ")
		if fi.Value != nil {
			sb.WriteString(e.expr(fi.Value))
		} else {
			sb.WriteString(e.resolve(fi.Name)) // field-punning shorthand
		}
	}
	sb.WriteByte('}')
	return sb.String()
}

// recordUpd emits a copy-and-override IIFE, since Go has no struct-update syntax.
func (e *emitter) recordUpd(x *ast.RecordUpd) string {
	goT := e.goType(e.info.Types[x])
	var sb strings.Builder
	fmt.Fprintf(&sb, "func() %s { __u := %s; ", goT, e.expr(x.Base))
	for _, fi := range x.Fields {
		val := e.expr(fi.Value)
		if fi.Value == nil {
			val = e.resolve(fi.Name)
		}
		fmt.Fprintf(&sb, "__u.%s = %s; ", exported(fi.Name), val)
	}
	sb.WriteString("return __u }()")
	return sb.String()
}

// typeArgsOf renders the `[T, …]` instantiation for a record literal from the
// type the checker recorded, or "" when the record is non-generic.
func (e *emitter) typeArgsOf(x ast.Expr) string {
	con, ok := types.Force(e.info.Types[x]).(*types.Con)
	if !ok || len(con.Args) == 0 {
		return ""
	}
	args := make([]string, len(con.Args))
	for i, a := range con.Args {
		args[i] = e.goType(a)
	}
	return "[" + strings.Join(args, ", ") + "]"
}

func (e *emitter) ident(name string) string {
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

func (e *emitter) call(c *ast.Call) string { return e.callParts(c.Fn, c.Args) }

// callParts emits an application of fn to args, used by both call and pipe.
func (e *emitter) callParts(fn ast.Expr, args []ast.Expr) string {
	if id, ok := fn.(*ast.Ident); ok {
		if goCall, ok := e.builtinCall(id.Name, args); ok {
			return goCall
		}
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = e.expr(a)
	}
	return e.expr(fn) + "(" + strings.Join(parts, ", ") + ")"
}

// pipe emits the desugared application the checker recorded for `x |> f(ā)`.
func (e *emitter) pipe(p *ast.Pipe) string {
	if eff, ok := e.info.Pipes[p]; ok {
		return e.expr(eff)
	}
	return e.callParts(p.Right, []ast.Expr{p.Left}) // fallback
}

// builtinCall maps the temporary M3 prelude built-ins to Go (replaced in M9).
func (e *emitter) builtinCall(name string, reiArgs []ast.Expr) (string, bool) {
	switch name {
	case "print_int", "print_string":
		e.imports["fmt"] = true
		args := make([]string, len(reiArgs))
		for i, a := range reiArgs {
			args[i] = e.expr(a)
		}
		return "fmt.Println(" + strings.Join(args, ", ") + ")", true
	}
	return "", false
}

func isExprStmt(s ast.Stmt) bool {
	_, ok := s.(*ast.ExprStmt)
	return ok
}

// fnName is the Go name for a top-level function. The prelude runtime generator
// sets manglePrefix so a stdlib `pub fn map` in module `option` becomes
// `reilib_option_map`, matching what moduleCall emits at call sites.
func (e *emitter) fnName(fn *ast.FnDecl) string {
	if e.manglePrefix != "" {
		return e.manglePrefix + fn.Name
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
func (e *emitter) goType(t types.Type) string {
	switch t := types.Force(t).(type) {
	case *types.Con:
		switch t.Name {
		case "Int":
			return "int"
		case "Float":
			return "float64"
		case "String":
			return "string"
		case "Bool":
			return "bool"
		case "Byte":
			return "byte"
		case "Unit":
			return "struct{}"
		case "List":
			return "[]" + e.goType(t.Args[0])
		case "Map":
			return "map[" + e.goType(t.Args[0]) + "]" + e.goType(t.Args[1])
		case "Option":
			e.usedOption = true
			return "Option" + e.goTypeArgs(t.Args)
		case "Result":
			e.usedResult = true
			return "Result" + e.goTypeArgs(t.Args)
		case "Error":
			return "error" // the prelude Error interface is Go's error (DYNAMICS.md §6)
		default:
			e.noteForeign(t.Name) // a "pkg.Type" from an imported rei module
			return t.Name + e.goTypeArgs(t.Args)
		}
	case *types.Tuple:
		e.usedTuples[len(t.Elems)] = true
		return tupleName(len(t.Elems)) + e.goTypeArgs(t.Elems)
	case *types.Ref:
		return "*" + e.goType(t.Elem)
	case *types.Fn:
		params := make([]string, len(t.Params))
		for i, p := range t.Params {
			params[i] = e.goType(p)
		}
		ret := e.goType(t.Result)
		if types.IsUnit(t.Result) {
			return fmt.Sprintf("func(%s)", strings.Join(params, ", "))
		}
		return fmt.Sprintf("func(%s) %s", strings.Join(params, ", "), ret)
	case *types.Var:
		return exported(t.Name) // Go type parameter (M6)
	default:
		return "any"
	}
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

// goTypeAST renders a surface type directly to Go, used for struct field types
// where the checker's resolved type is not threaded through.
func goTypeAST(t ast.Type) string {
	switch t := t.(type) {
	case *ast.NamedType:
		if t.Module == "" && len(t.Args) == 0 {
			switch t.Name {
			case "Int":
				return "int"
			case "Float":
				return "float64"
			case "String":
				return "string"
			case "Bool":
				return "bool"
			case "Byte":
				return "byte"
			case "Unit":
				return "struct{}"
			}
		}
		switch t.Name {
		case "List":
			return "[]" + goTypeAST(t.Args[0])
		case "Map":
			return "map[" + goTypeAST(t.Args[0]) + "]" + goTypeAST(t.Args[1])
		}
		if len(t.Args) == 0 {
			return t.Name
		}
		args := make([]string, len(t.Args))
		for i, a := range t.Args {
			args[i] = goTypeAST(a)
		}
		return t.Name + "[" + strings.Join(args, ", ") + "]"
	case *ast.VarType:
		return exported(t.Name)
	case *ast.RefType:
		return "*" + goTypeAST(t.Elem)
	case *ast.FnType:
		params := make([]string, len(t.Params))
		for i, p := range t.Params {
			params[i] = goTypeAST(p)
		}
		return "func(" + strings.Join(params, ", ") + ") " + goTypeAST(t.Result)
	default:
		return "any"
	}
}

func literalGo(l *ast.Literal) string {
	switch l.Kind.String() {
	case "true":
		return "true"
	case "false":
		return "false"
	default:
		if l.Lit == "()" {
			return "struct{}{}"
		}
		return l.Lit // int/float/string literals share Go's syntax for the M3 subset
	}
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
