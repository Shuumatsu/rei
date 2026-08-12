package codegen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	types "rei.dev/compiler/typing/types"
)

// Prelude/stdlib code generation: closures, tuples, lists, module-function calls,
// and the runtime preamble (Option/Result/TupleN + combinator implementations),
// emitted on demand per program (DYNAMICS.md §2/§3).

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
// (the Option/Result aliases and Tuple2 struct it references). It lives on *Usage
// (touching only usage flags) so both backends — the legacy surface walker and the
// core translator — record bridge dependencies through one routine.
func (u *Usage) noteBridgeUsage(mod, name string) {
	switch mod + "." + name {
	case "result.from_go":
		u.usedResult, u.usedOption, u.usedTuples[2] = true, true, true
	case "result.from_err":
		u.usedResult, u.usedOption = true, true
	case "option.from_ok":
		u.usedOption, u.usedTuples[2] = true, true
	}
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

// runtime emits the prelude Go the program actually uses and finalizes the merged
// Usage: it first derives transitive flags (a used option./result. combinator pulls
// in Option/Result) and, where the prelude itself needs imports (reflect/… for Show,
// the shared std packages for the Option/Result aliases), records them on u — so the
// caller must run runtime before reading u.imports. It reads p only to suppress an
// alias in the stdlib module that declares the type itself; both the legacy
// *Package and the core *transCtx satisfy typeDeclarer, so this prelude assembly
// is the single source of truth shared by both backends.
func (u *Usage) runtime(p typeDeclarer) string {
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

// typeDeclarer answers whether a package declares a prelude type itself, letting
// runtime() suppress a self-alias in the stdlib module that defines it. Both the
// legacy *Package and the core *transCtx implement it.
type typeDeclarer interface {
	declaresType(name string) bool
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
