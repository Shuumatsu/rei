package codegen

import (
	"fmt"
	"strconv"
	"strings"

	"rei/internal/ast"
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
	params := make([]string, len(x.Params))
	for i, cp := range x.Params {
		params[i] = closureParamName(cp.Pat) + " " + e.goType(ft.Params[i])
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

func closureParamName(p ast.Pattern) string {
	switch p := p.(type) {
	case *ast.BindPat:
		return goSafe(p.Name)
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
			e.line(goSafe(sp.Name) + " := " + field)
			e.line("_ = " + goSafe(sp.Name))
		case *ast.WildcardPat:
			// nothing to bind
		case *ast.TuplePat:
			e.bindTuplePat(sp, field)
		default:
			e.line("// let: unsupported tuple sub-pattern (codegen)")
		}
	}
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
	for n := range e.usedTuples {
		b.WriteString(e.tupleRuntime(n))
	}
	for k := range e.usedModuleF {
		if impl, ok := combinatorRuntime[k]; ok {
			b.WriteString(impl)
		}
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
