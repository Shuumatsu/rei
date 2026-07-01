package codegen

import (
	"fmt"
	goast "go/ast"
	gotoken "go/token"
	"sort"
	"strconv"
	"strings"

	"rei.dev/ffi"
	"rei.dev/sema"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// Prelude/stdlib code generation: closures, tuples, lists, module-function calls,
// and the runtime preamble (Option/Result/TupleN + combinator implementations),
// emitted on demand per program (DYNAMICS.md §2/§3).

// closure emits a Go function literal.
func (e *bodyCtx) closure(x *ast.Closure) goast.Expr {
	ft, ok := types.Force(e.info.Types[x]).(*types.Fn)
	if !ok {
		panic(unsupportedErr("internal: untyped closure"))
	}
	e.pushScope()
	defer e.popScope()
	params := &goast.FieldList{}
	var prologue []goast.Stmt
	for i, cp := range x.Params {
		name, binds := e.closureParam(cp.Pat, ft.Params[i])
		params.List = append(params.List, field(name, e.goType(ft.Params[i])))
		prologue = append(prologue, binds...)
	}
	fnType := &goast.FuncType{Params: params}
	if !types.IsUnit(ft.Result) {
		fnType.Results = results(e.goType(ft.Result))
	}
	// A closure is a Go function literal: its body always tail-`return`s, so reset
	// the placement (an enclosing `let x = …` assign/bare context must not leak in
	// and turn the closure's tail into an assignment with no return).
	var body []goast.Stmt
	if blk, ok := x.Body.(*ast.Block); ok && x.Result != nil {
		body = e.block(blk, ft.Result, placement{})
	} else {
		body = e.tailStmt(x.Body, ft.Result, placement{})
	}
	// A destructuring param (`|(a, b)|`) is named with a fresh Go temp; its
	// bindings are prepended to the body via the shared pattern-lowering path, so
	// closure params, let patterns, and match arms all bind through one routine.
	body = append(prologue, body...)
	return &goast.FuncLit{Type: fnType, Body: &goast.BlockStmt{List: body}}
}

// closureParam returns the Go parameter name for a closure parameter pattern and
// any statements that destructure it inside the body. A bare binder is the
// parameter name directly; a wildcard is `_`; anything else (a tuple/record/con
// pattern) binds to a fresh temp whose bindings are produced by the same
// pattern-lowering routine used by `let` and `match` (lowerPattern), so the
// scoping/renaming discipline is identical across all three binding sites.
func (e *bodyCtx) closureParam(p ast.Pattern, typ types.Type) (string, []goast.Stmt) {
	switch p := p.(type) {
	case *ast.BindPat:
		return e.declare(p.Name), nil
	case *ast.WildcardPat:
		return "_", nil
	default:
		tmp := e.freshTmp()
		lowered := e.lowerPattern(p, ident(tmp), typ)
		binds := append([]goast.Stmt{}, lowered.prologue...)
		binds = append(binds, lowered.binds...)
		return tmp, binds
	}
}

func (e *bodyCtx) tupleLit(x *ast.TupleLit) goast.Expr {
	tt, ok := types.Force(e.info.Types[x]).(*types.Tuple)
	if !ok {
		panic(unsupportedErr("internal: untyped tuple literal"))
	}
	e.usedTuples[len(tt.Elems)] = true
	return &goast.CompositeLit{
		Type: instantiate(ident(tupleName(len(tt.Elems))), e.goTypeArgs(tt.Elems)),
		Elts: e.exprs(x.Elems),
	}
}

func (e *bodyCtx) sliceLit(x *ast.SliceLit) goast.Expr {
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
// on demand; slice/map stay inlined compiler primitives (`reilib_slice_map(…)`).
func (e *bodyCtx) moduleCall(mod string, x *ast.MethodCall) goast.Expr {
	e.usedModuleF[mod+"."+x.Name] = true
	args := e.exprs(x.Args)
	// FFI bridge primitives are Go-implemented (reilib_), even under result/option.
	if isFFIBridge(mod, x.Name) {
		e.noteBridgeUsage(mod, x.Name)
		return call(ident("reilib_"+mod+"_"+x.Name), args...)
	}
	if mod == "option" || mod == "result" {
		e.imports[stdModulePath+"/"+mod] = true
		fn := goast.Expr(qualified(mod, exported(x.Name)))
		// Explicit type arguments where Go cannot infer them — a combinator type
		// parameter that occurs only inside its Option/Result (interface) argument,
		// e.g. result.map's error type (`result.Map[A, B, E](r, f)`).
		if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
			fn = instantiate(fn, e.goTypeArgs(targs))
		}
		return call(fn, args...)
	}
	// list/map primitives. Explicit type arguments where Go cannot infer them — a
	// `map.empty()` has no argument to infer its key/value types from, so they come
	// from the expected type (recorded in CallTypeArgs).
	prim := goast.Expr(ident("reilib_" + mod + "_" + x.Name))
	if targs := e.info.CallTypeArgs[x]; len(targs) > 0 && allResolved(targs) {
		prim = instantiate(prim, e.goTypeArgs(targs))
	}
	return call(prim, args...)
}

// isFFIBridge reports whether mod.name is a Go-implemented FFI bridge primitive
// (folding a nil-safe FFI shape into Result/Option), as opposed to an authored
// option/result combinator.
func isFFIBridge(mod, name string) bool {
	switch mod + "." + name {
	case "result.from_go", "result.from_err", "option.from_ok":
		return true
	}
	return false
}

// noteBridgeUsage marks the prelude pieces a bridge primitive's runtime depends on
// (the Option/Result aliases and Tuple2 struct it references).
func (e *bodyCtx) noteBridgeUsage(mod, name string) {
	switch mod + "." + name {
	case "result.from_go":
		e.usedResult, e.usedOption, e.usedTuples[2] = true, true, true
	case "result.from_err":
		e.usedResult, e.usedOption = true, true
	case "option.from_ok":
		e.usedOption, e.usedTuples[2] = true, true
	}
}

// useEarlyReturn emits the specialized early-return form of a recognized `use`
// (DYNAMICS.md §5). The propagated error/None re-wraps at the enclosing result
// type; the continuation is emitted inline.
func (e *bodyCtx) useEarlyReturn(info *sema.UseInfo, expected types.Type, place placement) []goast.Stmt {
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
		// if errv, __is := tmp.(ResultErr[aA, aE]); __is { return ResultErr[rB, rE]{errv.F0} }
		out = append(out, &goast.IfStmt{
			Init: &goast.AssignStmt{
				Lhs: []goast.Expr{ident(errv), ident("__is")},
				Tok: gotoken.DEFINE,
				Rhs: []goast.Expr{&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("ResultErr"), []goast.Expr{aA, aE})}},
			},
			Cond: ident("__is"),
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{
				Type: instantiate(ident("ResultErr"), []goast.Expr{rB, rE}),
				Elts: []goast.Expr{sel(ident(errv), "F0")},
			})}},
		})
		out = append(out, bind(sel(&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("ResultOk"), []goast.Expr{aA, aE})}, "F0"))...)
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
		out = append(out, bind(sel(&goast.TypeAssertExpr{X: ident(tmp), Type: instantiate(ident("OptionSome"), []goast.Expr{aA})}, "F0"))...)
	}
	return append(out, e.block(info.Rest, expected, place)...) // the continuation, inline
}

// ffiCall emits a call to an imported Go function with boundary marshaling
// derived from the rei result type (DYNAMICS.md §6): a Result<V, Error> result
// came from a Go (…, error) and is wrapped so no nil enters rei; a tuple result
// packs Go's multiple returns; everything else (scalars, slices, maps — a rei
// Slice<T> *is* a Go []T) passes through unchanged.
func (e *bodyCtx) ffiCall(pkg *ffi.Package, x *ast.MethodCall) goast.Expr {
	sig := pkg.Funcs[x.Name]
	if sig == nil {
		panic(unsupportedErr("internal: unknown foreign function"))
	}
	e.imports[pkg.Path] = true
	// Variadics are a call-site feature (DYNAMICS.md §6): a variadic signature
	// accepts 0+ trailing args, each emitted DIRECTLY into the native Go variadic
	// call — `pkg.F(a, b, c)` — letting Go handle the variadic (and auto-box any →
	// Dynamic). No list, no `xs...`. A non-variadic call is the same positional form.
	goCall := call(qualified(pkg.Name, sig.GoName), e.exprs(x.Args)...)
	return e.marshalResult(goCall, types.Force(e.info.Types[x]))
}

// marshalResult wraps a Go call expression into its rei value by structural
// nil-safety only (DYNAMICS.md §6): a nilable leaf (Option<&T> from a pointer,
// Option<Error> from an error) is wrapped so no nil enters rei; a multi-return is
// packed into a tuple, marshaling each element. Convention folds — (value, error)
// → Result, comma-ok → Option — are NOT applied here; those are the standard
// library's job (result.from_go, option.from_ok), since a Go `(T, error)` may
// return a meaningful value *and* an error (e.g. io.Read) and auto-folding would
// discard one. Shared by foreign function and method calls.
func (e *bodyCtx) marshalResult(goCall goast.Expr, resT types.Type) goast.Expr {
	if tup, ok := types.Force(resT).(*types.Tuple); ok {
		return e.marshalTuple(goCall, tup)
	}
	return e.marshalLeaf(goCall, resT)
}

// marshalLeaf wraps a single Go value into its rei type: a pointer's Option<&T>
// via reiOption (nil → None), an error's Option<Error> via reiOptErr; any other
// type (scalar, slice, map, foreign) passes through unchanged.
func (e *bodyCtx) marshalLeaf(goVal goast.Expr, t types.Type) goast.Expr {
	switch optionWrap(t) {
	case wrapPtr:
		e.usedFFIOption, e.usedOption = true, true
		return call(ident("reiOption"), goVal)
	case wrapErr:
		e.usedFFIOptErr, e.usedOption = true, true
		return call(ident("reiOptErr"), goVal)
	}
	return goVal
}

// marshalTuple packs a Go multi-return into a rei tuple, marshaling each element.
// With no nilable element it uses the reiTupleN helper (a one-liner); otherwise it
// destructures and wraps element-wise in an inline shim.
func (e *bodyCtx) marshalTuple(goCall goast.Expr, tup *types.Tuple) goast.Expr {
	n := len(tup.Elems)
	anyWrap := false
	for _, el := range tup.Elems {
		if optionWrap(el) != wrapNone {
			anyWrap = true
			break
		}
	}
	if !anyWrap {
		e.usedTuples[n], e.usedFFITuple[n] = true, true
		return call(ident(fmt.Sprintf("reiTuple%d", n)), goCall)
	}
	tGo := e.goType(tup)
	lhs := make([]goast.Expr, n)
	elts := make([]goast.Expr, n)
	for i := range tup.Elems {
		t := e.freshTmp()
		lhs[i] = ident(t)
		elts[i] = e.marshalLeaf(ident(t), tup.Elems[i])
	}
	body := []goast.Stmt{
		&goast.AssignStmt{Lhs: lhs, Tok: gotoken.DEFINE, Rhs: []goast.Expr{goCall}},
		ret(&goast.CompositeLit{Type: tGo, Elts: elts}),
	}
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(tGo)},
		Body: &goast.BlockStmt{List: body},
	})
}

// optionWrap classifies how a rei type's leading Option must be filled from a Go
// value: wrapPtr for Option<&T> (a Go pointer), wrapErr for Option<Error> (a Go
// error), wrapNone otherwise.
type optionWrapKind int

const (
	wrapNone optionWrapKind = iota
	wrapPtr
	wrapErr
)

func optionWrap(t types.Type) optionWrapKind {
	con, ok := types.Force(t).(*types.Con)
	if !ok || con.Name != "Option" || len(con.Args) != 1 {
		return wrapNone
	}
	switch a := types.Force(con.Args[0]).(type) {
	case *types.Ref:
		return wrapPtr
	case *types.Con:
		if a.Name == "Error" {
			return wrapErr
		}
	}
	return wrapNone
}

// FFI nil-safety helpers (DYNAMICS.md §6). The compiler wraps each nilable Go leaf
// so no nil enters rei; convention folds (→ Result / comma-ok → Option) live in the
// standard library instead (result.from_go, option.from_ok). Each is emitted only
// when used.
const reiOptionRuntime = `// reiOption marshals a Go *T into a rei Option<&T> (nil → None).
func reiOption[T any](p *T) Option[*T] {
	if p == nil {
		return OptionNone[*T]{}
	}
	return OptionSome[*T]{p}
}

`

const reiOptErrRuntime = `// reiOptErr marshals a Go error into a rei Option<Error> (nil → None).
func reiOptErr(e error) Option[error] {
	if e == nil {
		return OptionNone[error]{}
	}
	return OptionSome[error]{e}
}

`

// Construction marshalers (the reverse of reiOption): when a rei Option<&T> or
// Slice<Option<&T>> is written into a Go pointer / pointer-slice struct field, the
// Option is unwrapped — Some → the pointer, None → nil. This is the only structural
// glue the rei↔Go boundary needs to *build* a foreign struct (DYNAMICS.md §6).
const reiUnoptRuntime = `// reiUnopt marshals a rei Option<&T> into a Go *T (None → nil).
func reiUnopt[T any](o Option[*T]) *T {
	if s, ok := o.(OptionSome[*T]); ok {
		return s.F0
	}
	return nil
}

`

const reiUnoptSliceRuntime = `// reiUnoptSlice marshals a rei Slice<Option<&T>> into a Go []*T.
func reiUnoptSlice[T any](os []Option[*T]) []*T {
	out := make([]*T, len(os))
	for i, o := range os {
		out[i] = reiUnopt[T](o)
	}
	return out
}

`

// downcast emits `as<T>(d)` as a checked Go type assertion yielding Option<T>
// (DYNAMICS.md §6):
//
//	func() Option[T] {
//	  v, ok := d.(T)
//	  if ok { return OptionSome[T]{v} }
//	  return OptionNone[T]{}
//	}()
func (e *bodyCtx) downcast(x *ast.Downcast) goast.Expr {
	e.usedOption = true
	tGo := e.goTypeAST(x.Type)
	optGo := e.goType(types.Force(e.info.Types[x]))
	v, ok := e.freshTmp(), e.freshTmp()
	body := []goast.Stmt{
		&goast.AssignStmt{
			Lhs: []goast.Expr{ident(v), ident(ok)},
			Tok: gotoken.DEFINE,
			Rhs: []goast.Expr{&goast.TypeAssertExpr{X: e.expr(x.X), Type: tGo}},
		},
		&goast.IfStmt{
			Cond: ident(ok),
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{
				Type: instantiate(ident("OptionSome"), []goast.Expr{tGo}),
				Elts: []goast.Expr{ident(v)},
			})}},
		},
		ret(&goast.CompositeLit{Type: instantiate(ident("OptionNone"), []goast.Expr{tGo})}),
	}
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(optGo)},
		Body: &goast.BlockStmt{List: body},
	})
}

func isPreludeModuleName(name string) bool {
	switch name {
	case "option", "result", "slice", "map", "chan":
		return true
	}
	return false
}

// runtime emits the prelude Go the program actually uses and finalizes the merged
// Usage: it first derives transitive flags (a used option./result. combinator pulls
// in Option/Result) and, where the prelude itself needs imports (reflect/… for Show,
// the shared std packages for the Option/Result aliases), records them on u — so the
// caller must run runtime before reading u.imports. It reads p only to suppress an
// alias in the stdlib module that declares the type itself.
func (u *Usage) runtime(p *Package) string {
	// Combinators pull in the types they need.
	for k := range u.usedModuleF {
		if strings.HasPrefix(k, "option.") || k == "chan.try_recv" || k == "map.get" {
			u.usedOption = true
		}
		if strings.HasPrefix(k, "result.") {
			u.usedResult = true
		}
	}

	var b strings.Builder
	// Option/Result resolve to the shared rei standard-library package via type
	// aliases, so a value of `Option` is the *same* Go type across every compiled
	// rei package (cross-library interoperability). A module that declares the type
	// itself (the stdlib source) keeps its own definition.
	if u.usedOption && !p.declaresType("Option") {
		b.WriteString(u.preludeAlias("option", optionAliases))
	}
	if u.usedResult && !p.declaresType("Result") {
		b.WriteString(u.preludeAlias("result", resultAliases))
	}
	// FFI nil-safety helpers — emitted after the Option alias they build on, so a
	// foreign call's nilable leaf wraps with a one-liner (reiOption / reiOptErr).
	if u.usedFFIOption {
		b.WriteString(reiOptionRuntime)
	}
	if u.usedFFIOptErr {
		b.WriteString(reiOptErrRuntime)
	}
	if u.usedFFIUnopt || u.usedFFIUnoptS {
		b.WriteString(reiUnoptRuntime)
	}
	if u.usedFFIUnoptS {
		b.WriteString(reiUnoptSliceRuntime)
	}
	// Emit in a deterministic order so output is reproducible.
	arities := make([]int, 0, len(u.usedTuples))
	for n := range u.usedTuples {
		arities = append(arities, n)
	}
	sort.Ints(arities)
	for _, n := range arities {
		b.WriteString(tupleRuntime(n))
	}
	// reiTupleN helpers pack a Go multi-return into a TupleN (centralized FFI shim).
	ffiTupleArities := make([]int, 0, len(u.usedFFITuple))
	for n := range u.usedFFITuple {
		ffiTupleArities = append(ffiTupleArities, n)
	}
	sort.Ints(ffiTupleArities)
	for _, n := range ffiTupleArities {
		b.WriteString(reiTupleRuntime(n))
	}
	// list/map combinators stay inlined primitives; option/result are calls into
	// the shared package and emit no runtime here.
	fns := make([]string, 0, len(u.usedModuleF))
	for k := range u.usedModuleF {
		fns = append(fns, k)
	}
	sort.Strings(fns)
	for _, k := range fns {
		if impl, ok := combinatorRuntime[k]; ok {
			b.WriteString(impl)
		}
	}
	if u.usedShow {
		u.imports["reflect"] = true
		u.imports["strconv"] = true
		u.imports["strings"] = true
		u.imports["fmt"] = true
		u.imports["sort"] = true
		u.imports["unicode"] = true
		b.WriteString(reiShowRuntime)
	}
	return b.String()
}

func tupleRuntime(n int) string {
	tps := make([]string, n)
	fields := make([]string, n)
	for i := range n {
		tps[i] = fmt.Sprintf("T%d any", i)
		fields[i] = fmt.Sprintf("F%d T%d", i, i)
	}
	return "type Tuple" + strconv.Itoa(n) + "[" + strings.Join(tps, ", ") + "] struct { " + strings.Join(fields, "; ") + " }\n\n"
}

// reiTupleRuntime emits the n-ary FFI tuple-packing helper, e.g.
// `func reiTuple2[T0, T1 any](v0 T0, v1 T1) Tuple2[T0, T1] { return Tuple2[T0, T1]{v0, v1} }`,
// so a Go multi-return packs into a rei tuple with a one-liner call site.
func reiTupleRuntime(n int) string {
	tps := make([]string, n)
	params := make([]string, n)
	vals := make([]string, n)
	for i := range n {
		tps[i] = fmt.Sprintf("T%d", i)
		params[i] = fmt.Sprintf("v%d T%d", i, i)
		vals[i] = fmt.Sprintf("v%d", i)
	}
	tn := "Tuple" + strconv.Itoa(n)
	targs := strings.Join(tps, ", ")
	return fmt.Sprintf("func reiTuple%d[%s any](%s) %s[%s] { return %s[%s]{%s} }\n\n",
		n, targs, strings.Join(params, ", "), tn, targs, tn, targs, strings.Join(vals, ", "))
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
func (u *Usage) preludeAlias(pkg, aliases string) string {
	u.imports[stdModulePath+"/"+pkg] = true
	return aliases
}

// declaresType reports whether the package declares the named type itself (the
// stdlib modules declare Option/Result, so they must not alias to themselves). The
// prelude names it is asked about (Option/Result) are never file-qualified, so a
// direct lookup by the resolved Go name is exact.
func (p *Package) declaresType(name string) bool {
	_, ok := p.adtVariants[name]
	return ok
}

var combinatorRuntime = map[string]string{
	"slice.map": `func reilib_slice_map[A any, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs { out[i] = f(x) }
	return out
}

`,
	"slice.filter": `func reilib_slice_filter[A any](xs []A, f func(A) bool) []A {
	var out []A
	for _, x := range xs { if f(x) { out = append(out, x) } }
	return out
}

`,
	"slice.len": `func reilib_slice_len[A any](xs []A) int { return len(xs) }

`,
	// map combinators: a Map<k, v> is a Go map[K]V (K comparable). `empty` needs
	// explicit type arguments at the call site (it has no argument to infer from);
	// the rest infer K/V from the map argument. `set` mutates and returns the map
	// (Go map reference semantics, like a Slice is a Go slice).
	"map.empty": `func reilib_map_empty[K comparable, V any]() map[K]V { return map[K]V{} }

`,
	"map.set": `func reilib_map_set[K comparable, V any](m map[K]V, k K, v V) map[K]V { m[k] = v; return m }

`,
	"map.get": `func reilib_map_get[K comparable, V any](m map[K]V, k K) Option[V] {
	if v, ok := m[k]; ok { return OptionSome[V]{v} }
	return OptionNone[V]{}
}

`,
	"map.len": `func reilib_map_len[K comparable, V any](m map[K]V) int { return len(m) }

`,
	"map.contains": `func reilib_map_contains[K comparable, V any](m map[K]V, k K) bool { _, ok := m[k]; return ok }

`,
	// FFI bridge folds: turn a nil-safe FFI shape into a Result/Option per a Go
	// convention. Explicit and opt-in (the compiler never folds automatically).
	"result.from_go": `// reilib_result_from_go folds a Go (value, error) pair into a Result.
func reilib_result_from_go[A any](pair Tuple2[A, Option[error]]) Result[A, error] {
	if e, ok := pair.F1.(OptionSome[error]); ok {
		return ResultErr[A, error]{e.F0}
	}
	return ResultOk[A, error]{pair.F0}
}

`,
	"result.from_err": `// reilib_result_from_err folds a Go bare error into a Result<Unit, Error>.
func reilib_result_from_err(e Option[error]) Result[struct{}, error] {
	if some, ok := e.(OptionSome[error]); ok {
		return ResultErr[struct{}, error]{some.F0}
	}
	return ResultOk[struct{}, error]{struct{}{}}
}

`,
	"option.from_ok": `// reilib_option_from_ok folds a Go comma-ok (value, found) pair into an Option.
func reilib_option_from_ok[A any](pair Tuple2[A, bool]) Option[A] {
	if pair.F1 {
		return OptionSome[A]{pair.F0}
	}
	return OptionNone[A]{}
}

`,
	// Channel operations over a rei Chan<T> (a Go channel). recv/try_recv accept a
	// receive direction (so a bi- or recv-only Go channel works); send a send one.
	"chan.recv": `func reilib_chan_recv[A any](ch <-chan A) A { return <-ch }

`,
	"chan.send": `func reilib_chan_send[A any](ch chan<- A, v A) struct{} { ch <- v; return struct{}{} }

`,
	"chan.try_recv": `// reilib_chan_try_recv receives without blocking: None if nothing is ready or closed.
func reilib_chan_try_recv[A any](ch <-chan A) Option[A] {
	select {
	case v, ok := <-ch:
		if ok {
			return OptionSome[A]{v}
		}
		return OptionNone[A]{}
	default:
		return OptionNone[A]{}
	}
}

`,
}

// debugCall emits the `debug` intrinsics (the rei-flavored debugging output that
// renders values in rei syntax via reiShow, as opposed to a passthrough Go fmt).
// Output goes to stderr so it never pollutes the program's stdout. printf does
// not append a newline (the format owns it); print does.
func (e *bodyCtx) debugCall(x *ast.MethodCall) goast.Expr {
	e.usedShow = true
	e.imports["os"] = true
	switch x.Name {
	case "print":
		if len(x.Args) != 1 {
			panic(unsupportedErr("internal: debug.print arity not validated by sema"))
		}
		// os.Stderr.WriteString(reiShow(arg) + "\n")
		return call(sel(sel(ident("os"), "Stderr"), "WriteString"),
			&goast.BinaryExpr{X: call(ident("reiShow"), e.expr(x.Args[0])), Op: gotoken.ADD, Y: strLit("\n")})
	case "printf":
		return e.debugPrintf(x)
	}
	panic(unsupportedErr("internal: unknown debug function"))
}

// debugPrintf expands `debug.printf("… {} …", ā)` at compile time into a string
// concatenation with one reiShow(arg) per `{}` hole. The format must be a string
// literal (the checker enforces this and the hole/arg count); here we only emit.
func (e *bodyCtx) debugPrintf(x *ast.MethodCall) goast.Expr {
	write := func(arg goast.Expr) goast.Expr {
		return call(sel(sel(ident("os"), "Stderr"), "WriteString"), arg)
	}
	lit, ok := x.Args[0].(*ast.Literal)
	if !ok || lit.Kind != token.STRING {
		panic(unsupportedErr("internal: debug.printf format must be a string literal"))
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
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 32)
	case reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'g', -1, 64)
	case reflect.Bool:
		if rv.Bool() {
			return "true"
		}
		return "false"
	case reflect.String:
		return strconv.Quote(rv.String())
	}
	return fmt.Sprintf("%v", rv.Interface())
}

func reiShowStruct(rv reflect.Value) string {
	name := rv.Type().Name()
	switch {
	case strings.HasPrefix(name, "OptionSome"):
		return "Some(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "OptionNone"):
		return "None"
	case strings.HasPrefix(name, "ResultOk"):
		return "Ok(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "ResultErr"):
		return "Err(" + reiShow(rv.FieldByName("F0").Interface()) + ")"
	case strings.HasPrefix(name, "Tuple"):
		parts := make([]string, rv.NumField())
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	t := rv.Type()
	if base, _, ok := strings.Cut(name, "["); ok {
		name = base // drop generic type arguments from the displayed name
	}
	if rv.NumField() == 0 {
		return name
	}
	parts := make([]string, rv.NumField())
	// A positional variant struct (fields F0, F1, …) shows as Name(v0, …); a
	// record shows with its field labels.
	if reiPositionalFields(t) {
		for i := range parts {
			parts[i] = reiShow(rv.Field(i).Interface())
		}
		return name + "(" + strings.Join(parts, ", ") + ")"
	}
	for i := range parts {
		parts[i] = reiLowerFirst(t.Field(i).Name) + ": " + reiShow(rv.Field(i).Interface())
	}
	return name + "{" + strings.Join(parts, ", ") + "}"
}

func reiPositionalFields(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Name != "F"+strconv.Itoa(i) {
			return false
		}
	}
	return true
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
