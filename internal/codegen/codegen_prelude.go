package codegen

import (
	"fmt"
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
func (e *emitter) closure(x *ast.Closure) string {
	ft, ok := types.Force(e.info.Types[x]).(*types.Fn)
	if !ok {
		return "/* untyped closure */"
	}
	e.pushScope()
	defer e.popScope()
	params := make([]string, len(x.Params))
	for i, cp := range x.Params {
		params[i] = e.closureParam(cp.Pat) + " " + e.goType(ft.Params[i])
	}
	ret := ""
	if !types.IsUnit(ft.Result) {
		ret = " " + e.goType(ft.Result)
	}
	inner := e.capture(func() {
		if x.Result != nil {
			if blk, ok := x.Body.(*ast.Block); ok {
				e.block(blk, ft.Result)
				return
			}
		}
		e.armReturn(x.Body, ft.Result)
	})
	return "func(" + strings.Join(params, ", ") + ")" + ret + " {\n" + inner + "}"
}

func (e *emitter) closureParam(p ast.Pattern) string {
	switch p := p.(type) {
	case *ast.BindPat:
		return e.declare(p.Name)
	default:
		return "_"
	}
}

func (e *emitter) tupleLit(x *ast.TupleLit) string {
	tt, ok := types.Force(e.info.Types[x]).(*types.Tuple)
	if !ok {
		return "/* untyped tuple */"
	}
	e.usedTuples[len(tt.Elems)] = true
	parts := make([]string, len(x.Elems))
	for i, el := range x.Elems {
		parts[i] = e.expr(el)
	}
	return tupleName(len(tt.Elems)) + e.goTypeArgs(tt.Elems) + "{" + strings.Join(parts, ", ") + "}"
}

func (e *emitter) listLit(x *ast.ListLit) string {
	ct, ok := types.Force(e.info.Types[x]).(*types.Con)
	elemGo := "any"
	if ok && len(ct.Args) == 1 {
		elemGo = e.goType(ct.Args[0])
	}
	parts := make([]string, len(x.Elems))
	for i, el := range x.Elems {
		parts[i] = e.expr(el)
	}
	lit := "[]" + elemGo + "{" + strings.Join(parts, ", ") + "}"
	if x.HasTail {
		return "append(" + lit + ", " + e.expr(x.Tail) + "...)"
	}
	return lit
}

// moduleCall emits a prelude module-function call as `reilib_<mod>_<fn>(args)`.
func (e *emitter) moduleCall(mod string, x *ast.MethodCall) string {
	key := mod + "." + x.Name
	e.usedModuleF[key] = true
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		args[i] = e.expr(a)
	}
	return "reilib_" + mod + "_" + x.Name + "(" + strings.Join(args, ", ") + ")"
}

// bindTuplePat binds the elements of a tuple pattern from a path expression
// (e.g. `__t` or `__t.F0`), recursing into nested tuples.
func (e *emitter) bindTuplePat(p *ast.TuplePat, path string) {
	for i, sub := range p.Elems {
		field := path + ".F" + strconv.Itoa(i)
		switch sp := sub.(type) {
		case *ast.BindPat:
			g := e.declare(sp.Name)
			e.line(g + " := " + field)
			e.line("_ = " + g)
		case *ast.WildcardPat:
			// nothing to bind
		case *ast.TuplePat:
			e.bindTuplePat(sp, field)
		default:
			e.line("// let: unsupported tuple sub-pattern (codegen)")
		}
	}
}

// useEarlyReturn emits the specialized early-return form of a recognized `use`
// (DYNAMICS.md §5). The propagated error/None re-wraps at the enclosing result
// type; the continuation is emitted inline.
func (e *emitter) useEarlyReturn(info *sema.UseInfo, expected types.Type) {
	argT, _ := types.Force(e.info.Types[info.ArgExpr]).(*types.Con)
	resT, _ := types.Force(expected).(*types.Con)
	tmp := e.freshTmp()
	e.line(tmp + " := " + e.expr(info.ArgExpr))

	bind := func(goExpr string) {
		if len(info.Pats) == 1 {
			if bp, ok := info.Pats[0].(*ast.BindPat); ok {
				g := e.declare(bp.Name)
				e.line(g + " := " + goExpr)
				e.line("_ = " + g)
				return
			}
		}
		e.line("_ = " + goExpr)
	}

	switch info.Module + "." + info.Fn {
	case "result.try":
		aA, aE := e.goType(argT.Args[0]), e.goType(argT.Args[1])
		rB, rE := e.goType(resT.Args[0]), e.goType(resT.Args[1])
		errv := e.freshTmp()
		e.line("if " + errv + ", __is := " + tmp + ".(ResultErr[" + aA + ", " + aE + "]); __is {")
		e.indent++
		e.line("return ResultErr[" + rB + ", " + rE + "]{" + errv + ".Error}")
		e.indent--
		e.line("}")
		bind(tmp + ".(ResultOk[" + aA + ", " + aE + "]).Value")
	case "option.then":
		aA := e.goType(argT.Args[0])
		rB := e.goType(resT.Args[0])
		e.line("if _, __is := " + tmp + ".(OptionNone[" + aA + "]); __is {")
		e.indent++
		e.line("return OptionNone[" + rB + "]{}")
		e.indent--
		e.line("}")
		bind(tmp + ".(OptionSome[" + aA + "]).Value")
	}
	e.block(info.Rest, expected) // the continuation, inline
}

// ffiCall emits a call to an imported Go function, with (T, error) → Result
// boundary marshaling (DYNAMICS.md §6).
func (e *emitter) ffiCall(pkg *ffi.Package, x *ast.MethodCall) string {
	sig := pkg.Funcs[x.Name]
	if sig == nil {
		return "/* unknown foreign function */"
	}
	e.imports[pkg.Path] = true
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		args[i] = e.expr(a)
	}
	goCall := pkg.Name + "." + sig.GoName + "(" + strings.Join(args, ", ") + ")"

	if sig.Wrap != ffi.WrapError {
		return goCall
	}
	// (T, error) → Result<T, Error>, wrapped at the boundary so no nil enters
	// rei-typed code.
	resT := e.goType(e.info.Types[x]) // Result[T, error]
	con, _ := types.Force(e.info.Types[x]).(*types.Con)
	tGo := "any"
	if con != nil && len(con.Args) == 2 {
		tGo = e.goType(con.Args[0])
	}
	v, err := e.freshTmp(), e.freshTmp()
	var b strings.Builder
	fmt.Fprintf(&b, "func() %s { %s, %s := %s; if %s != nil { return ResultErr[%s, error]{%s} }; return ResultOk[%s, error]{%s} }()",
		resT, v, err, goCall, err, tGo, err, tGo, v)
	return b.String()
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
	if e.usedOption {
		b.WriteString(optionRuntime)
	}
	if e.usedResult {
		b.WriteString(resultRuntime)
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

const optionRuntime = `type Option[A any] interface{ isOption() }
type OptionSome[A any] struct{ Value A }
type OptionNone[A any] struct{}

func (OptionSome[A]) isOption() {}
func (OptionNone[A]) isOption() {}

`

const resultRuntime = `type Result[A any, E any] interface{ isResult() }
type ResultOk[A any, E any] struct{ Value A }
type ResultErr[A any, E any] struct{ Error E }

func (ResultOk[A, E]) isResult() {}
func (ResultErr[A, E]) isResult() {}

`

var combinatorRuntime = map[string]string{
	"option.map": `func reilib_option_map[A any, B any](o Option[A], f func(A) B) Option[B] {
	if s, ok := o.(OptionSome[A]); ok { return OptionSome[B]{f(s.Value)} }
	return OptionNone[B]{}
}

`,
	"option.then": `func reilib_option_then[A any, B any](o Option[A], f func(A) Option[B]) Option[B] {
	if s, ok := o.(OptionSome[A]); ok { return f(s.Value) }
	return OptionNone[B]{}
}

`,
	"option.or": `func reilib_option_or[A any](o Option[A], d A) A {
	if s, ok := o.(OptionSome[A]); ok { return s.Value }
	return d
}

`,
	"result.map": `func reilib_result_map[A any, B any, E any](r Result[A, E], f func(A) B) Result[B, E] {
	if ok, isok := r.(ResultOk[A, E]); isok { return ResultOk[B, E]{f(ok.Value)} }
	er := r.(ResultErr[A, E])
	return ResultErr[B, E]{er.Error}
}

`,
	"result.try": `func reilib_result_try[A any, B any, E any](r Result[A, E], f func(A) Result[B, E]) Result[B, E] {
	if ok, isok := r.(ResultOk[A, E]); isok { return f(ok.Value) }
	er := r.(ResultErr[A, E])
	return ResultErr[B, E]{er.Error}
}

`,
	"result.map_err": `func reilib_result_map_err[A any, E any, F any](r Result[A, E], f func(E) F) Result[A, F] {
	if ok, isok := r.(ResultOk[A, E]); isok { return ResultOk[A, F]{ok.Value} }
	er := r.(ResultErr[A, E])
	return ResultErr[A, F]{f(er.Error)}
}

`,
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
func (e *emitter) debugCall(x *ast.MethodCall) string {
	e.usedShow = true
	e.imports["os"] = true
	switch x.Name {
	case "print":
		if len(x.Args) != 1 {
			return "/* debug.print: bad arity */"
		}
		return "os.Stderr.WriteString(reiShow(" + e.expr(x.Args[0]) + ") + \"\\n\")"
	case "printf":
		return e.debugPrintf(x)
	}
	return "/* unknown debug function */"
}

// debugPrintf expands `debug.printf("… {} …", ā)` at compile time into a string
// concatenation with one reiShow(arg) per `{}` hole. The format must be a string
// literal (the checker enforces this and the hole/arg count); here we only emit.
func (e *emitter) debugPrintf(x *ast.MethodCall) string {
	lit, ok := x.Args[0].(*ast.Literal)
	if !ok || lit.Kind != token.STRING {
		return "/* debug.printf: format must be a string literal */"
	}
	segs, ok := parseFormatSegments(lit.Lit)
	if !ok { // unparseable (e.g. raw string): print it verbatim
		return "os.Stderr.WriteString(" + lit.Lit + ")"
	}
	args := x.Args[1:]
	var b strings.Builder
	b.WriteString("os.Stderr.WriteString(")
	b.WriteString(strconv.Quote(segs[0]))
	for i := 1; i < len(segs); i++ {
		hole := `""` // missing arg — the checker already reported the mismatch
		if i-1 < len(args) {
			hole = "reiShow(" + e.expr(args[i-1]) + ")"
		}
		b.WriteString(" + " + hole + " + " + strconv.Quote(segs[i]))
	}
	b.WriteString(")")
	return b.String()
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
