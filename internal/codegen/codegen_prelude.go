package codegen

import (
	"fmt"
	goast "go/ast"
	gotoken "go/token"
	"sort"
	"strconv"
	"strings"

	"rei/internal/ast"
	"rei/internal/ffi"
	"rei/internal/sema"
	"rei/internal/token"
	"rei/internal/types"
)

// Prelude/stdlib code generation: closures, tuples, lists, module-function calls,
// and the runtime preamble (Option/Result/TupleN + combinator implementations),
// emitted on demand per program (DYNAMICS.md §2/§3).

// closure emits a Go function literal.
func (e *emitter) closure(x *ast.Closure) goast.Expr {
	ft, ok := types.Force(e.info.Types[x]).(*types.Fn)
	if !ok {
		return rawExpr("/* untyped closure */")
	}
	e.pushScope()
	defer e.popScope()
	params := &goast.FieldList{}
	for i, cp := range x.Params {
		params.List = append(params.List, field(e.closureParam(cp.Pat), e.goType(ft.Params[i])))
	}
	fnType := &goast.FuncType{Params: params}
	if !types.IsUnit(ft.Result) {
		fnType.Results = results(e.goType(ft.Result))
	}
	var body []goast.Stmt
	if blk, ok := x.Body.(*ast.Block); ok && x.Result != nil {
		body = e.block(blk, ft.Result)
	} else {
		body = e.tailStmt(x.Body, ft.Result)
	}
	return &goast.FuncLit{Type: fnType, Body: &goast.BlockStmt{List: body}}
}

func (e *emitter) closureParam(p ast.Pattern) string {
	switch p := p.(type) {
	case *ast.BindPat:
		return e.declare(p.Name)
	default:
		return "_"
	}
}

func (e *emitter) tupleLit(x *ast.TupleLit) goast.Expr {
	tt, ok := types.Force(e.info.Types[x]).(*types.Tuple)
	if !ok {
		return rawExpr("/* untyped tuple */")
	}
	e.usedTuples[len(tt.Elems)] = true
	return &goast.CompositeLit{
		Type: instantiate(ident(tupleName(len(tt.Elems))), e.goTypeArgs(tt.Elems)),
		Elts: e.exprs(x.Elems),
	}
}

func (e *emitter) listLit(x *ast.ListLit) goast.Expr {
	ct, ok := types.Force(e.info.Types[x]).(*types.Con)
	var elemGo goast.Expr = ident("any")
	if ok && len(ct.Args) == 1 {
		elemGo = e.goType(ct.Args[0])
	}
	lit := &goast.CompositeLit{Type: &goast.ArrayType{Elt: elemGo}, Elts: e.exprs(x.Elems)}
	if x.HasTail {
		return &goast.CallExpr{Fun: ident("append"), Args: []goast.Expr{lit, e.expr(x.Tail)}, Ellipsis: 1}
	}
	return lit
}

// moduleCall emits a prelude module-function call. option/result combinators are
// calls into the shared rei standard-library package (`option.Map(…)`), imported
// on demand; list/map stay inlined compiler primitives (`reilib_list_map(…)`).
func (e *emitter) moduleCall(mod string, x *ast.MethodCall) goast.Expr {
	e.usedModuleF[mod+"."+x.Name] = true
	args := e.exprs(x.Args)
	if mod == "option" || mod == "result" {
		e.imports[stdModulePath+"/"+mod] = true
		return call(qualified(mod, exported(x.Name)), args...)
	}
	return call(ident("reilib_"+mod+"_"+x.Name), args...)
}

// bindTuplePat binds the elements of a tuple pattern from a path expression
// (e.g. `__m1` or `__m1.F0`), recursing into nested tuples.
func (e *emitter) bindTuplePat(p *ast.TuplePat, path goast.Expr) []goast.Stmt {
	var out []goast.Stmt
	for i, sub := range p.Elems {
		field := sel(path, "F"+strconv.Itoa(i))
		switch sp := sub.(type) {
		case *ast.BindPat:
			g := e.declare(sp.Name)
			out = append(out, define(ident(g), field), blank(ident(g)))
		case *ast.WildcardPat:
			// nothing to bind
		case *ast.TuplePat:
			out = append(out, e.bindTuplePat(sp, field)...)
		default:
			out = append(out, rawStmt("// let: unsupported tuple sub-pattern (codegen)"))
		}
	}
	return out
}

// useEarlyReturn emits the specialized early-return form of a recognized `use`
// (DYNAMICS.md §5). The propagated error/None re-wraps at the enclosing result
// type; the continuation is emitted inline.
func (e *emitter) useEarlyReturn(info *sema.UseInfo, expected types.Type) []goast.Stmt {
	argT, _ := types.Force(e.info.Types[info.ArgExpr]).(*types.Con)
	resT, _ := types.Force(expected).(*types.Con)
	tmp := e.freshTmp()
	out := []goast.Stmt{define(ident(tmp), e.expr(info.ArgExpr))}

	bind := func(goExpr goast.Expr) []goast.Stmt {
		if len(info.Pats) == 1 {
			if bp, ok := info.Pats[0].(*ast.BindPat); ok {
				g := e.declare(bp.Name)
				return []goast.Stmt{define(ident(g), goExpr), blank(ident(g))}
			}
		}
		return []goast.Stmt{blank(goExpr)}
	}

	switch info.Module + "." + info.Fn {
	case "result.try":
		aA, aE := e.goType(argT.Args[0]), e.goType(argT.Args[1])
		rB, rE := e.goType(resT.Args[0]), e.goType(resT.Args[1])
		errv := e.freshTmp()
		// if errv, __is := tmp.(ResultErr[aA, aE]); __is { return ResultErr[rB, rE]{errv.Error} }
		out = append(out, &goast.IfStmt{
			Init: &goast.AssignStmt{
				Lhs: []goast.Expr{ident(errv), ident("__is")},
				Tok: gotoken.DEFINE,
				Rhs: []goast.Expr{&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("ResultErr"), []goast.Expr{aA, aE})}},
			},
			Cond: ident("__is"),
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{
				Type: instantiate(ident("ResultErr"), []goast.Expr{rB, rE}),
				Elts: []goast.Expr{sel(ident(errv), "Error")},
			})}},
		})
		out = append(out, bind(sel(&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("ResultOk"), []goast.Expr{aA, aE})}, "Value"))...)
	case "option.then":
		aA := e.goType(argT.Args[0])
		rB := e.goType(resT.Args[0])
		// if _, __is := tmp.(OptionNone[aA]); __is { return OptionNone[rB]{} }
		out = append(out, &goast.IfStmt{
			Init: &goast.AssignStmt{
				Lhs: []goast.Expr{ident("_"), ident("__is")},
				Tok: gotoken.DEFINE,
				Rhs: []goast.Expr{&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("OptionNone"), []goast.Expr{aA})}},
			},
			Cond: ident("__is"),
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{Type: instantiate(ident("OptionNone"), []goast.Expr{rB})})}},
		})
		out = append(out, bind(sel(&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("OptionSome"), []goast.Expr{aA})}, "Value"))...)
	}
	return append(out, e.block(info.Rest, expected)...) // the continuation, inline
}

// ffiCall emits a call to an imported Go function, with (T, error) → Result
// boundary marshaling (DYNAMICS.md §6).
func (e *emitter) ffiCall(pkg *ffi.Package, x *ast.MethodCall) goast.Expr {
	sig := pkg.Funcs[x.Name]
	if sig == nil {
		return rawExpr("/* unknown foreign function */")
	}
	e.imports[pkg.Path] = true
	goCall := call(qualified(pkg.Name, sig.GoName), e.exprs(x.Args)...)

	if sig.Wrap != ffi.WrapError {
		return goCall
	}
	// (T, error) → Result<T, Error>, wrapped at the boundary so no nil enters
	// rei-typed code:
	//   func() Result[T, error] {
	//     v, err := goCall
	//     if err != nil { return ResultErr[T, error]{err} }
	//     return ResultOk[T, error]{v}
	//   }()
	resT := e.goType(e.info.Types[x]) // Result[T, error]
	con, _ := types.Force(e.info.Types[x]).(*types.Con)
	var tGo goast.Expr = ident("any")
	if con != nil && len(con.Args) == 2 {
		tGo = e.goType(con.Args[0])
	}
	v, err := e.freshTmp(), e.freshTmp()
	body := []goast.Stmt{
		&goast.AssignStmt{Lhs: []goast.Expr{ident(v), ident(err)}, Tok: gotoken.DEFINE, Rhs: []goast.Expr{goCall}},
		&goast.IfStmt{
			Cond: &goast.BinaryExpr{X: ident(err), Op: gotoken.NEQ, Y: ident("nil")},
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{
				Type: instantiate(ident("ResultErr"), []goast.Expr{tGo, ident("error")}),
				Elts: []goast.Expr{ident(err)},
			})}},
		},
		ret(&goast.CompositeLit{
			Type: instantiate(ident("ResultOk"), []goast.Expr{tGo, ident("error")}),
			Elts: []goast.Expr{ident(v)},
		}),
	}
	lit := &goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(resT)},
		Body: &goast.BlockStmt{List: body},
	}
	return call(lit)
}

func isPreludeModuleName(name string) bool {
	switch name {
	case "option", "result", "list":
		return true
	}
	return false
}

// runtime emits the prelude Go that the program actually uses.
func (e *emitter) runtime() string {
	// Combinators pull in the types they need.
	for k := range e.usedModuleF {
		if strings.HasPrefix(k, "option.") {
			e.usedOption = true
		}
		if strings.HasPrefix(k, "result.") {
			e.usedResult = true
		}
	}

	var b strings.Builder
	// Option/Result resolve to the shared rei standard-library package via type
	// aliases, so a value of `Option` is the *same* Go type across every compiled
	// rei package (cross-library interoperability). A module that declares the type
	// itself (the stdlib source) keeps its own definition.
	if e.usedOption && !e.declaresType("Option") {
		b.WriteString(e.preludeAlias("option", optionAliases))
	}
	if e.usedResult && !e.declaresType("Result") {
		b.WriteString(e.preludeAlias("result", resultAliases))
	}
	// Emit in a deterministic order so output is reproducible.
	arities := make([]int, 0, len(e.usedTuples))
	for n := range e.usedTuples {
		arities = append(arities, n)
	}
	sort.Ints(arities)
	for _, n := range arities {
		b.WriteString(e.tupleRuntime(n))
	}
	// list/map combinators stay inlined primitives; option/result are calls into
	// the shared package and emit no runtime here.
	fns := make([]string, 0, len(e.usedModuleF))
	for k := range e.usedModuleF {
		fns = append(fns, k)
	}
	sort.Strings(fns)
	for _, k := range fns {
		if impl, ok := combinatorRuntime[k]; ok {
			b.WriteString(impl)
		}
	}
	if e.usedShow {
		e.imports["reflect"] = true
		e.imports["strconv"] = true
		e.imports["strings"] = true
		e.imports["fmt"] = true
		e.imports["sort"] = true
		e.imports["unicode"] = true
		b.WriteString(reiShowRuntime)
	}
	return b.String()
}

func (e *emitter) tupleRuntime(n int) string {
	tps := make([]string, n)
	fields := make([]string, n)
	for i := 0; i < n; i++ {
		tps[i] = fmt.Sprintf("T%d any", i)
		fields[i] = fmt.Sprintf("F%d T%d", i, i)
	}
	return "type Tuple" + strconv.Itoa(n) + "[" + strings.Join(tps, ", ") + "] struct { " + strings.Join(fields, "; ") + " }\n\n"
}

// stdModulePath is the Go module path of the shared rei standard library, whose
// packages (option, result, …) are imported by every compiled rei program so the
// prelude types are a single shared Go type across packages and libraries. The
// driver materializes it for `rei run`/`rei build`.
const stdModulePath = "rei.dev/std"

// Type aliases bind a package's bare prelude names to the shared package, so
// `Option` is identical to rei.dev/std/option.Option everywhere (and constructor,
// match, and `use` codegen need no qualification — the bare names are aliases).
const optionAliases = "type Option[A any] = option.Option[A]\n" +
	"type OptionSome[A any] = option.OptionSome[A]\n" +
	"type OptionNone[A any] = option.OptionNone[A]\n\n"
const resultAliases = "type Result[A any, E any] = result.Result[A, E]\n" +
	"type ResultOk[A any, E any] = result.ResultOk[A, E]\n" +
	"type ResultErr[A any, E any] = result.ResultErr[A, E]\n\n"

// preludeAlias registers the shared package import and returns its alias block.
func (e *emitter) preludeAlias(pkg, aliases string) string {
	e.imports[stdModulePath+"/"+pkg] = true
	return aliases
}

// declaresType reports whether this module declares the named type itself (the
// stdlib modules declare Option/Result, so they must not alias to themselves).
func (e *emitter) declaresType(name string) bool {
	_, ok := e.adtVariants[name]
	return ok
}

var combinatorRuntime = map[string]string{
	"list.map": `func reilib_list_map[A any, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs { out[i] = f(x) }
	return out
}

`,
	"list.filter": `func reilib_list_filter[A any](xs []A, f func(A) bool) []A {
	var out []A
	for _, x := range xs { if f(x) { out = append(out, x) } }
	return out
}

`,
	"list.len": `func reilib_list_len[A any](xs []A) int { return len(xs) }

`,
}

// debugCall emits the `debug` intrinsics (the rei-flavored debugging output that
// renders values in rei syntax via reiShow, as opposed to a passthrough Go fmt).
// Output goes to stderr so it never pollutes the program's stdout. printf does
// not append a newline (the format owns it); print does.
func (e *emitter) debugCall(x *ast.MethodCall) goast.Expr {
	e.usedShow = true
	e.imports["os"] = true
	switch x.Name {
	case "print":
		if len(x.Args) != 1 {
			return rawExpr("/* debug.print: bad arity */")
		}
		// os.Stderr.WriteString(reiShow(arg) + "\n")
		return call(sel(sel(ident("os"), "Stderr"), "WriteString"),
			&goast.BinaryExpr{X: call(ident("reiShow"), e.expr(x.Args[0])), Op: gotoken.ADD, Y: strLit("\n")})
	case "printf":
		return e.debugPrintf(x)
	}
	return rawExpr("/* unknown debug function */")
}

// debugPrintf expands `debug.printf("… {} …", ā)` at compile time into a string
// concatenation with one reiShow(arg) per `{}` hole. The format must be a string
// literal (the checker enforces this and the hole/arg count); here we only emit.
func (e *emitter) debugPrintf(x *ast.MethodCall) goast.Expr {
	write := func(arg goast.Expr) goast.Expr {
		return call(sel(sel(ident("os"), "Stderr"), "WriteString"), arg)
	}
	lit, ok := x.Args[0].(*ast.Literal)
	if !ok || lit.Kind != token.STRING {
		return rawExpr("/* debug.printf: format must be a string literal */")
	}
	segs, ok := parseFormatSegments(lit.Lit)
	if !ok { // unparseable (e.g. raw string): print it verbatim
		return write(&goast.BasicLit{Kind: gotoken.STRING, Value: lit.Lit})
	}
	args := x.Args[1:]
	// Fold the segments and holes into a left-associative `a + b + c` chain.
	expr := goast.Expr(strLit(segs[0]))
	for i := 1; i < len(segs); i++ {
		var hole goast.Expr = strLit("") // missing arg — the checker already reported the mismatch
		if i-1 < len(args) {
			hole = call(ident("reiShow"), e.expr(args[i-1]))
		}
		expr = &goast.BinaryExpr{X: &goast.BinaryExpr{X: expr, Op: gotoken.ADD, Y: hole}, Op: gotoken.ADD, Y: strLit(segs[i])}
	}
	return write(expr)
}

// parseFormatSegments splits a quoted format literal into the literal text around
// each `{}` hole, yielding holeCount+1 segments; `{{`/`}}` unescape to `{`/`}`.
// ok is false when the literal cannot be unquoted (e.g. a raw string).
func parseFormatSegments(quoted string) ([]string, bool) {
	s, err := strconv.Unquote(quoted)
	if err != nil {
		return nil, false
	}
	var segs []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			if i+1 < len(s) && s[i+1] == '{' {
				cur.WriteByte('{')
				i++
			} else if i+1 < len(s) && s[i+1] == '}' {
				segs = append(segs, cur.String())
				cur.Reset()
				i++
			} else {
				cur.WriteByte(c) // lone '{' kept literally
			}
		case '}':
			if i+1 < len(s) && s[i+1] == '}' {
				cur.WriteByte('}')
				i++
			} else {
				cur.WriteByte(c)
			}
		default:
			cur.WriteByte(c)
		}
	}
	segs = append(segs, cur.String())
	return segs, true
}

// reiShowRuntime renders any rei value in rei surface syntax for debugging
// (strings are quoted). Prelude wrapper types are recognized by shape; user
// records and ADT variants get a structural rendering. Emitted only when the
// program uses a debug intrinsic.
const reiShowRuntime = `func reiShow(v any) string {
	switch x := v.(type) {
	case nil:
		return "()"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case byte:
		return strconv.Itoa(int(x))
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return strconv.Quote(x)
	case struct{}:
		return "()"
	}
	return reiShowReflect(reflect.ValueOf(v))
}

func reiShowReflect(rv reflect.Value) string {
	if !rv.IsValid() {
		return "()"
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		parts := make([]string, rv.Len())
		for i := range parts {
			parts[i] = reiShow(rv.Index(i).Interface())
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		parts := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			parts = append(parts, reiShow(k.Interface())+": "+reiShow(rv.MapIndex(k).Interface()))
		}
		sort.Strings(parts)
		return "{" + strings.Join(parts, ", ") + "}"
	case reflect.Pointer:
		if rv.IsNil() {
			return "nil"
		}
		return "&" + reiShowReflect(rv.Elem())
	case reflect.Struct:
		return reiShowStruct(rv)
	}
	return fmt.Sprintf("%v", rv.Interface())
}

func reiShowStruct(rv reflect.Value) string {
	name := rv.Type().Name()
	switch {
	case strings.HasPrefix(name, "OptionSome"):
		return "Some(" + reiShow(rv.FieldByName("Value").Interface()) + ")"
	case strings.HasPrefix(name, "OptionNone"):
		return "None"
	case strings.HasPrefix(name, "ResultOk"):
		return "Ok(" + reiShow(rv.FieldByName("Value").Interface()) + ")"
	case strings.HasPrefix(name, "ResultErr"):
		return "Err(" + reiShow(rv.FieldByName("Error").Interface()) + ")"
	case strings.HasPrefix(name, "Tuple"):
		parts := make([]string, rv.NumField())
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	t := rv.Type()
	parts := make([]string, rv.NumField())
	for i := range parts {
		parts[i] = reiLowerFirst(t.Field(i).Name) + ": " + reiShow(rv.Field(i).Interface())
	}
	if base, _, ok := strings.Cut(name, "["); ok {
		name = base // drop generic type arguments from the displayed name
	}
	if len(parts) == 0 {
		return name
	}
	return name + "{" + strings.Join(parts, ", ") + "}"
}

// reiLowerFirst inverts codegen's field export (radius -> Radius), so a record
// prints with its rei field names.
func reiLowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
`
