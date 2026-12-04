// Package ffi loads Go packages with go/packages and surfaces their exports as
// rei signatures via go/types (FFI.md). It maps Go's exported functions,
// constants, variables, and named types (with their methods) to rei: the full
// numeric width set, strings/bools, slices and maps (zero-copy — a rei Slice<T> is
// a Go []T and Map<K,V> a Go map[K]V), pointers (→ Option<&T>), multi-return
// tuples, function types, named/defined types (→ nominal pkg.T with their method
// sets), and the canonical (T, error) → Result / bare error → Result<Unit, Error>
// marshaling. A Go export's leading capital is lower-cased on import (Atoi → atoi);
// codegen maps it back. Generics, channels, and the dynamic boundary follow.
package ffi

import (
	"fmt"
	gotypes "go/types"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/packages"

	reitok "rei.dev/compiler/syntax/token"
	"rei.dev/compiler/typing/types"
)

// FnSig is an imported function or method surfaced as a rei signature. All
// boundary marshaling is derivable from the rei Param/Result types, so codegen
// needs no separate plan. A Go generic function carries its type variables and
// their bounds (translated from the Go constraints); Vars is empty for the
// monomorphic case.
//
// A Go variadic `func(T, ...U)` surfaces with Variadic set and its trailing
// parameter as the ELEMENT type U (not a Slice<U>): variadics are a CALL-SITE
// feature. A rei caller writes `f(t, u1, u2, …)` with zero or more trailing args,
// each checked against U; codegen emits them directly into the Go call —
// `pkg.F(t, u1, u2)` — letting Go handle the variadic natively (no list, no
// `xs...`). So with Dynamic a universal coercion target (FFI.md), plain
// `fmt.println("hi")` / `fmt.println("a", "b")` surface and run. The fixed
// parameters (Params[:len-1] when Variadic) are checked positionally as usual.
//
// A function with a parameter or result that has no rei representation is NOT
// dropped (FFI.md: "becomes opaque; the import still succeeds"). It is
// surfaced opaque-with-reason: Opaque holds the precise reason (e.g. "parameter 2
// has unsupported type uintptr"); Params/Result are nil. The import succeeds and
// the name resolves, but *calling* it is a precise error naming the offending
// type — not the misleading "package has no exported function".
type FnSig struct {
	GoName   string                      // the original exported Go name (e.g. "Atoi")
	Params   []types.Type                // rei parameter types (nil when Opaque); when Variadic, the last is the element type U
	Result   types.Type                  // rei result type (nil when Opaque)
	Vars     []*types.Var                // type variables (Go type parameters), if generic
	Bounds   map[*types.Var][]*types.Con // per-variable constraints, from Go's
	Variadic bool                        // Go variadic: last Params entry is the element type U, accepting 0+ trailing args
	Opaque   string                      // non-empty ⇒ unrepresentable; the call-site reason
}

// ValueSig is an imported constant or package variable surfaced as a rei value
// (referenced as `pkg.name`, read-only).
type ValueSig struct {
	GoName string
	Type   types.Type
}

// ForeignType is a surfaced Go named type (a defined type or struct): its rei
// nominal name "pkg.T", the Go selector/import path to reference it, and its
// surfaced method set (rei method name → signature, self implicit). A value of a
// foreign type is held and passed; its methods are called as `v.method(…)`, and
// structurally it satisfies any rei interface whose methods it covers.
type ForeignType struct {
	Name       string            // qualified rei name, e.g. "regexp.Regexp"
	PkgName    string            // the Go selector, e.g. "regexp"
	ImportPath string            // the Go import path, e.g. "regexp"
	Methods    map[string]*FnSig // rei method name (lower-cased) → signature

	// IsStruct marks a type whose underlying is a struct: it is a literal-
	// constructible rei record (FFI.md). Fields holds its EXPORTED fields in
	// declaration order — a rei `pkg::T { f: v }` checks against them and `e.f`
	// projects them; codegen maps the rei field name back to GoName.
	IsStruct bool
	Fields   []ForeignField

	// IsInterface marks a type whose underlying is a non-empty interface. Its
	// Methods are the interface's method set; a concrete foreign type structurally
	// satisfies it where its own method set covers them (E-Iface across the FFI).
	IsInterface bool
	Derives     []string
	IsIntegral  bool
	IsFloating  bool
}

type ForeignField struct {
	ReiName    string
	GoName     string
	Type       types.Type
	UnoptPtr   bool
	UnoptSlice bool
	UnoptErr   bool
	UnoptIface bool
}

// Package is a loaded Go package's surfaced API. Types holds every named type
// referenced by the surfaced API (from this package or, transitively, others), so
// codegen can qualify and import each one.
type Package struct {
	Path   string
	Name   string                  // the Go package clause name (the call-site identifier)
	Funcs  map[string]*FnSig       // rei name (lower-cased) → function signature
	Values map[string]*ValueSig    // rei name (lower-cased) → constant/var
	Types  map[string]*ForeignType // qualified name "pkg.T" → foreign named type

	// tparams maps a generic function's Go type parameters to rei type variables
	// while that function is being surfaced (so mapType resolves type-param uses).
	tparams map[*gotypes.TypeParam]*types.Var
}

// Loader caches loaded Go packages keyed by (import path, resolution dir), so a
// package imported by several modules — or several times within one module set —
// runs the expensive packages.Load only once (REVIEW.md M4). The cache is keyed by
// both path and dir because the same import path can resolve to a different package
// from a different directory; a cached *Package is read-only after construction, so
// sharing it across checkers/modules is safe. A Loader is safe for concurrent use.
//
// Prefer threading an explicit *Loader (for test isolation and a bounded lifetime)
// over a global; the package-level Load remains for one-off callers with no Loader.
type Loader struct {
	mu    sync.Mutex
	cache map[loaderKey]loaderEntry
}

type loaderKey struct{ path, dir string }

type loaderEntry struct {
	pkg *Package
	err error
}

// NewLoader returns an empty FFI loader.
func NewLoader() *Loader { return &Loader{cache: map[loaderKey]loaderEntry{}} }

// Load loads a Go package by import path, returning a cached result for a repeated
// (path, dir). dir is the directory the Go toolchain resolves the import from (a
// project-local package is found relative to it); it is an explicit input, never
// the ambient process cwd. The returned *Package is read-only and may be shared.
func (l *Loader) Load(path, dir string) (*Package, error) {
	key := loaderKey{path: path, dir: dir}
	l.mu.Lock()
	if e, ok := l.cache[key]; ok {
		l.mu.Unlock()
		return e.pkg, e.err
	}
	l.mu.Unlock()
	// Load outside the lock: packages.Load is the expensive op and need not be
	// serialized across distinct keys. A concurrent duplicate load of the same key
	// is harmless (the result is identical and read-only); the cache simply keeps
	// whichever lands last.
	pkg, err := load(path, dir)
	l.mu.Lock()
	l.cache[key] = loaderEntry{pkg: pkg, err: err}
	l.mu.Unlock()
	return pkg, err
}

// Load loads a Go package by import path and surfaces its exported API without any
// caching (one-off callers with no Loader). dir is the directory the Go toolchain
// resolves the import from (a project-local package is found relative to it); it is
// an explicit input, never the ambient process cwd — pass the project/file's
// absolute directory. An empty dir defers to go/packages' default (the process
// cwd), used only by callers with no project context.
func Load(path, dir string) (*Package, error) { return load(path, dir) }

func load(path, dir string) (*Package, error) {
	cfg := &packages.Config{Mode: packages.NeedName | packages.NeedTypes, Dir: dir}
	pkgs, err := packages.Load(cfg, path)
	if err != nil {
		return nil, err
	}
	if len(pkgs) == 0 || pkgs[0].Types == nil {
		return nil, fmt.Errorf("could not load package %q", path)
	}
	if len(pkgs[0].Errors) > 0 {
		return nil, fmt.Errorf("loading %q: %v", path, pkgs[0].Errors[0])
	}
	out := &Package{
		Path: path, Name: pkgs[0].Name,
		Funcs: map[string]*FnSig{}, Values: map[string]*ValueSig{}, Types: map[string]*ForeignType{},
	}
	scope := pkgs[0].Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch obj := obj.(type) {
		case *gotypes.Func:
			sig, ok := obj.Type().(*gotypes.Signature)
			if !ok || sig.Recv() != nil {
				continue
			}
			// Always surface the function: a partially-unmappable one becomes
			// opaque-with-reason (FFI.md), never dropped.
			out.Funcs[reiFieldName(name)] = out.mapSignature(name, sig)
		case *gotypes.Const, *gotypes.Var:
			// A surfaced constant or package var, referenced as `pkg.name`.
			if t := out.mapType(obj.Type()); t != nil {
				if _, isVar := obj.(*gotypes.Var); isVar {
					if named, ok := gotypes.Unalias(obj.Type()).(*gotypes.Named); ok && !isError(named) {
						if it, ok := named.Underlying().(*gotypes.Interface); ok && !it.Empty() {
							t = &types.Con{Name: "Option", Args: []types.Type{t}}
						}
					}
				}
				out.Values[reiFieldName(name)] = &ValueSig{GoName: name, Type: t}
			}
		case *gotypes.TypeName:
			// Surface EVERY exported named type — its fields (if a struct) and its
			// method set — so it is constructible/inspectable even when no exported
			// function mentions it (e.g. most go/ast node types). Aliases and generic
			// types are left to transitive surfacing via mapType.
			if named, ok := obj.Type().(*gotypes.Named); ok && named.TypeParams() == nil {
				out.surfaceNamed(named)
			}
		}
	}
	return out, nil
}

// mapSignature converts a Go function signature to a rei one. It always returns a
// non-nil FnSig: a part with no rei representation makes the function opaque (the
// returned FnSig has Opaque set to the precise reason and nil Params/Result), so
// the import still succeeds (FFI.md) and a CALL surfaces that exact reason
// rather than a misleading "no exported function". A generic function's type
// parameters become rei type variables and their Go constraints become rei
// bounds; an unrepresentable constraint (a `~T`/union type set, or a method
// interface not yet surfaced) makes the function opaque.
//
// A variadic Go `func(T, ...U)` surfaces its trailing `...U` as the element type
// U with Variadic set; the call site (typecheck) accepts 0+ trailing args each checked
// against U, and codegen emits them directly into the native Go variadic call.
func (p *Package) mapSignature(goName string, sig *gotypes.Signature) *FnSig {
	opaque := func(reason string) *FnSig { return &FnSig{GoName: goName, Opaque: reason} }
	var vars []*types.Var
	bounds := map[*types.Var][]*types.Con{}
	if tpl := sig.TypeParams(); tpl != nil {
		p.tparams = map[*gotypes.TypeParam]*types.Var{}
		defer func() { p.tparams = nil }()
		for tparam := range tpl.TypeParams() {
			v := &types.Var{Name: lowerFirst(tparam.Obj().Name())}
			vars = append(vars, v)
			p.tparams[tparam] = v
		}
		for i := 0; i < tpl.Len(); i++ {
			b, ok := mapConstraint(tpl.At(i).Constraint())
			if !ok {
				return opaque(fmt.Sprintf("type parameter %s has an unsupported constraint", tpl.At(i).Obj().Name()))
			}
			if len(b) > 0 {
				bounds[vars[i]] = b
			}
		}
	}
	n := sig.Params().Len()
	params := make([]types.Type, 0, n)
	for i := range n {
		pt := sig.Params().At(i).Type()
		// The last parameter of a variadic Go function has slice type `[]U`; surface
		// its element `U` directly (Variadic set). The call site accepts 0+ trailing
		// args each checked against U; codegen emits them into the native Go call.
		if sig.Variadic() && i == n-1 {
			elem := pt.(*gotypes.Slice).Elem()
			t := p.mapType(elem)
			if t == nil {
				return opaque(fmt.Sprintf("variadic parameter %d has unsupported element type %s", i+1, elem))
			}
			params = append(params, t)
			continue
		}
		t := p.mapType(pt)
		if t == nil {
			return opaque(fmt.Sprintf("parameter %d has unsupported type %s", i+1, pt))
		}
		// A *T PARAMETER surfaces as &T, not Option<&T>. The nil-safety rule (nil →
		// Option) guards values flowing INTO rei; an argument flows OUT, and rei has
		// no nil, so a rei reference passed to Go is always a valid pointer. This
		// keeps pointer arguments ergonomic and direct in codegen (the `&` IS the
		// pointer). A *T RESULT stays Option<&T> (Go may return nil — mapResults).
		if ptr, ok := pt.(*gotypes.Pointer); ok {
			if elem := p.mapType(ptr.Elem()); elem != nil {
				t = &types.Ref{Elem: elem}
			}
		}
		params = append(params, t)
	}
	result := p.mapResults(sig.Results())
	if result == nil {
		return opaque(unsupportedResult(p, sig.Results()))
	}
	return &FnSig{GoName: goName, Params: params, Result: result, Vars: vars, Bounds: bounds, Variadic: sig.Variadic()}
}

// unsupportedResult names the first unrepresentable result for a precise call-site
// diagnostic (mapResults already established that one exists).
func unsupportedResult(p *Package, res *gotypes.Tuple) string {
	for i := 0; i < res.Len(); i++ {
		rt := res.At(i).Type()
		if p.mapType(rt) == nil {
			if res.Len() == 1 {
				return fmt.Sprintf("result has unsupported type %s", rt)
			}
			return fmt.Sprintf("result %d has unsupported type %s", i+1, rt)
		}
	}
	return "result has an unsupported type"
}

// mapConstraint translates a Go type-parameter constraint to rei bounds, returning
// (bounds, supported). Only the constraints with a rei counterpart are supported:
// `any` (no bound), `comparable` (Comparable), and `cmp.Ordered` (Ord). A `~T`/union
// type set or a method interface has no rei bound form yet → unsupported.
func mapConstraint(c gotypes.Type) ([]*types.Con, bool) {
	if named, ok := c.(*gotypes.Named); ok && named.Obj() != nil && named.Obj().Pkg() != nil {
		if named.Obj().Name() == "Ordered" && named.Obj().Pkg().Path() == "cmp" {
			return []*types.Con{{Name: "Ord"}}, true
		}
	}
	iface, ok := c.Underlying().(*gotypes.Interface)
	if !ok {
		return nil, false
	}
	if iface.Empty() {
		return nil, true // `any` → no bound
	}
	if iface.IsComparable() && iface.NumMethods() == 0 {
		return []*types.Con{{Name: "Comparable"}}, true
	}
	return nil, false
}

// mapResults maps a Go result tuple to the rei result type, mapping each result
// independently and bundling (none → Unit, one → itself, many → tuple). The
// compiler performs only nil-safety here (a Go `error` becomes Option<Error>, a
// pointer Option<&T>); folding the (value, error)/comma-ok conventions into a
// Result/Option is the standard library's job (result.from_go, option.from_ok),
// since a `(T, error)` Go API may return a meaningful value *and* an error (e.g.
// io.Read) — auto-folding to Result would discard one. Returns nil if any result
// type is unrepresentable.
//
//	()                -> Unit
//	(T)               -> T
//	(error)           -> Option<Error>
//	(T, error)        -> (T, Option<Error>)
//	(A, B, …)         -> (A, B, …)
func (p *Package) mapResults(res *gotypes.Tuple) types.Type {
	vals := make([]types.Type, 0, res.Len())
	for v := range res.Variables() {
		vt := v.Type()
		t := p.mapType(vt)
		if t == nil {
			return nil
		}
		if named, ok := gotypes.Unalias(vt).(*gotypes.Named); ok && !isError(named) {
			if it, ok := named.Underlying().(*gotypes.Interface); ok && !it.Empty() {
				t = &types.Con{Name: "Option", Args: []types.Type{t}}
			}
		}
		vals = append(vals, t)
	}
	return bundle(vals)
}

// bundle collapses value types into one rei type: none → Unit, one → itself,
// many → a tuple.
func bundle(vals []types.Type) types.Type {
	switch len(vals) {
	case 0:
		return types.Unit
	case 1:
		return vals[0]
	default:
		return &types.Tuple{Elems: vals}
	}
}

// mapType maps a Go type to its rei type, or nil if it has no rei representation.
// Slices/arrays/maps map structurally (a rei Slice<T> is a Go []T, a Map<K,V> a Go
// map[K]V — zero-copy). Each Go numeric width maps to its own rei type. A named
// type surfaces as a nominal pkg.T (with its methods). nil means "unrepresentable"
// — surfaced as a clear error, never a silent miscompile.
func (p *Package) mapType(t gotypes.Type) types.Type {
	switch t := gotypes.Unalias(t).(type) { // resolve `any` and other type aliases
	case *gotypes.Basic:
		return mapBasic(t)
	case *gotypes.Slice:
		if el := p.mapType(t.Elem()); el != nil {
			return &types.Con{Name: "Slice", Args: []types.Type{el}} // a rei Slice<T> *is* a Go []T (zero-copy)
		}
	case *gotypes.Array:
		// A Go fixed array `[N]T` is a *value* type (copied, fixed length) — NOT
		// interchangeable with a slice `[]T`. Mapping it to Slice would silently
		// conflate a copy with a zero-copy view (and miscompile, since `[N]T` is not
		// assignable to `[]T`). Leave it unrepresentable so it surfaces as a clear
		// "unsupported type" error rather than a broken-Go miscompile; a Go API that
		// returns a fixed array can be wrapped on the Go side to return a slice.
		return nil
	case *gotypes.Map:
		k, v := p.mapType(t.Key()), p.mapType(t.Elem())
		if k != nil && v != nil {
			return &types.Con{Name: "Map", Args: []types.Type{k, v}}
		}
	case *gotypes.Pointer:
		// A Go pointer is nilable, so it surfaces as Option<&T> (nil → None); the
		// reference is zero-copy. (In a (*T, error) result the nil is absorbed by
		// the error channel instead — see mapResults.)
		if el := p.mapType(t.Elem()); el != nil {
			return &types.Con{Name: "Option", Args: []types.Type{&types.Ref{Elem: el}}}
		}
	case *gotypes.Named:
		// A Go `error` is nilable, so it surfaces as Option<Error> (nil → None) —
		// nil-safety only; folding (value, error) into a Result is the stdlib's job.
		if isError(t) {
			return &types.Con{Name: "Option", Args: []types.Type{errorType()}}
		}
		// `any` (a named alias for the empty interface) → Dynamic.
		if it, ok := t.Underlying().(*gotypes.Interface); ok && it.Empty() {
			return &types.Con{Name: "Dynamic"}
		}
		return p.surfaceNamed(t)
	case *gotypes.Interface:
		// `interface{}` / `any` → Dynamic (opaque; recover via the as<T> downcast).
		if t.Empty() {
			return &types.Con{Name: "Dynamic"}
		}
	case *gotypes.Chan:
		// chan T / <-chan T / chan<- T → Chan<T>; recv/send happen via the `chan`
		// stdlib (chan.recv, chan.send, chan.try_recv).
		if el := p.mapType(t.Elem()); el != nil {
			return &types.Con{Name: "Chan", Args: []types.Type{el}}
		}
	case *gotypes.Signature:
		return p.mapFuncType(t)
	case *gotypes.TypeParam:
		// A use of a generic function's type parameter → its rei type variable
		// (registered while the function is being surfaced).
		if v := p.tparams[t]; v != nil {
			return v
		}
	}
	return nil
}

// surfaceNamed registers a Go named type as a nominal rei type pkg.T and surfaces
// its exported method set, then returns the nominal Con. The type is registered
// before its methods are walked, so a self-referential method (one mentioning the
// type) terminates. `error` is special-cased elsewhere (→ rei Error), not here.
func (p *Package) surfaceNamed(n *gotypes.Named) types.Type {
	obj := n.Obj()
	if obj == nil || obj.Pkg() == nil {
		return nil // a builtin like `error`/`comparable`: handled by isError, not here
	}
	qual := obj.Pkg().Name() + "." + obj.Name()
	con := &types.Con{Name: qual}
	if _, done := p.Types[qual]; done {
		return con
	}
	ft := &ForeignType{Name: qual, PkgName: obj.Pkg().Name(), ImportPath: obj.Pkg().Path(), Methods: map[string]*FnSig{}}
	p.Types[qual] = ft // register first: terminates recursion on self-referential methods
	var ms *gotypes.MethodSet
	if _, isIface := n.Underlying().(*gotypes.Interface); isIface {
		ms = gotypes.NewMethodSet(n)
	} else {
		ms = gotypes.NewMethodSet(gotypes.NewPointer(n))
	}
	for _, method := range sortedMethodSelection(ms) {
		m, ok := method.Obj().(*gotypes.Func)
		if !ok || !m.Exported() {
			continue
		}
		msig, ok := m.Type().(*gotypes.Signature)
		if !ok || msig.TypeParams() != nil {
			continue // a generic method has no monomorphic rei form yet
		}
		// Always surface the method: a variadic one accepts 0+ trailing args at the
		// call site, a partially-unmappable one is opaque-with-reason (FFI.md)
		// — never dropped.
		ft.Methods[reiMethodName(m.Name())] = p.mapSignature(m.Name(), msig)
	}
	// Surface the type's *shape* (FFI.md). A struct becomes a literal-
	// constructible record: its exported fields are surfaced (recursively surfacing
	// any types they mention into p.Types). A field whose type has no rei form is
	// omitted — it stays Go-zero on construction and is unreadable from rei. An
	// interface becomes structurally satisfiable (its Methods are its method set).
	switch u := n.Underlying().(type) {
	case *gotypes.Basic:
		if bt := mapBasic(u); bt != nil {
			ft.IsIntegral = types.IsIntegral(bt)
			ft.IsFloating = types.IsFloating(bt)
			switch bt {
			case types.Bool:
				ft.Derives = []string{"Comparable", "Eq", "Hash", "Show", "Clone"}
			default:
				ft.Derives = []string{"Comparable", "Ord", "Eq", "Hash", "Show", "Clone"}
			}
		}
	case *gotypes.Struct:
		ft.IsStruct = true
		for i := 0; i < u.NumFields(); i++ {
			f := u.Field(i)
			if !f.Exported() {
				continue
			}
			if fieldT := p.mapType(f.Type()); fieldT != nil {
				unaliased := gotypes.Unalias(f.Type())
				_, isPtr := unaliased.(*gotypes.Pointer)
				isPtrSlice := false
				if sl, ok := unaliased.(*gotypes.Slice); ok {
					_, isPtrSlice = gotypes.Unalias(sl.Elem()).(*gotypes.Pointer)
				}
				isErr := false
				isIface := false
				if named, ok := unaliased.(*gotypes.Named); ok {
					if isError(named) {
						isErr = true
					} else if it, ok := named.Underlying().(*gotypes.Interface); ok && !it.Empty() {
						isIface = true
						fieldT = &types.Con{Name: "Option", Args: []types.Type{fieldT}}
					}
				}
				ft.Fields = append(ft.Fields, ForeignField{
					ReiName:    reiFieldName(f.Name()),
					GoName:     f.Name(),
					Type:       fieldT,
					UnoptPtr:   isPtr,
					UnoptSlice: isPtrSlice,
					UnoptErr:   isErr,
					UnoptIface: isIface,
				})
			}
		}
	case *gotypes.Interface:
		ft.IsInterface = true
	}
	return con
}

// mapFuncType maps a Go function type (a func-typed parameter or result) to a rei
// fn type. To keep the boundary copy-free, only functions whose result needs no
// marshaling are supported here: a single non-error result, or none. Functions
// returning (T, error) or multiple values require an adapting wrapper and follow.
func (p *Package) mapFuncType(sig *gotypes.Signature) types.Type {
	if sig.Recv() != nil || sig.Variadic() || sig.TypeParams() != nil {
		return nil
	}
	res := sig.Results()
	if res.Len() > 1 || (res.Len() == 1 && isError(res.At(0).Type())) {
		return nil
	}
	params := make([]types.Type, 0, sig.Params().Len())
	for v := range sig.Params().Variables() {
		vt := v.Type()
		t := p.mapType(vt)
		if t == nil {
			return nil
		}
		if named, ok := gotypes.Unalias(vt).(*gotypes.Named); ok && !isError(named) {
			if it, ok := named.Underlying().(*gotypes.Interface); ok && !it.Empty() {
				t = &types.Con{Name: "Option", Args: []types.Type{t}}
			}
		}
		params = append(params, t)
	}
	result := types.Type(types.Unit)
	if res.Len() == 1 {
		rt := res.At(0).Type()
		if result = p.mapType(rt); result == nil {
			return nil
		}
		if named, ok := gotypes.Unalias(rt).(*gotypes.Named); ok && !isError(named) {
			if it, ok := named.Underlying().(*gotypes.Interface); ok && !it.Empty() {
				result = &types.Con{Name: "Option", Args: []types.Type{result}}
			}
		}
	}
	return &types.Fn{Params: params, Result: result}
}

func mapBasic(b *gotypes.Basic) types.Type {
	switch b.Kind() {
	case gotypes.Int:
		return types.Int
	case gotypes.Int8:
		return types.Int8
	case gotypes.Int16:
		return types.Int16
	case gotypes.Int32: // also Go `rune`, indistinguishable at the type level
		return types.Int32
	case gotypes.Int64:
		return types.Int64
	case gotypes.Uint:
		return types.Uint
	case gotypes.Uint8: // also Go `byte`
		return types.Byte
	case gotypes.Uint16:
		return types.Uint16
	case gotypes.Uint32:
		return types.Uint32
	case gotypes.Uint64:
		return types.Uint64
	case gotypes.Float32:
		return types.Float32
	case gotypes.Float64:
		return types.Float
	case gotypes.String:
		return types.String
	case gotypes.Bool:
		return types.Bool
	// Untyped constant kinds (e.g. math.Pi is an untyped float) take their default
	// rei type, matching how Go's untyped constants default.
	case gotypes.UntypedInt:
		return types.Int
	case gotypes.UntypedFloat:
		return types.Float
	case gotypes.UntypedString:
		return types.String
	case gotypes.UntypedBool:
		return types.Bool
	case gotypes.UntypedRune:
		return types.Int32
	default:
		return nil // Uintptr, Complex64/128, UnsafePointer: no safe rei type
	}
}

func isError(t gotypes.Type) bool {
	named, ok := t.(*gotypes.Named)
	return ok && named.Obj() != nil && named.Obj().Name() == "error" && named.Obj().Pkg() == nil
}

// errorType is the rei prelude Error type, translated to Go's `error`.
func errorType() types.Type { return &types.Con{Name: "Error"} }

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}

// reiFieldName is the rei name for a Go struct field: its leading capital
// lower-cased, with a trailing `_` appended when that would collide with a rei
// keyword. Many go/ast position fields are named for the construct
// (`Return`/`Type`/`If`/…), whose lower-cased form is a keyword and so illegal as
// a rei identifier; the trailing `_` keeps them writable. Codegen maps back via
// the field's GoName, so the emitted Go field name is unaffected.
func reiFieldName(goName string) string {
	name := lowerFirst(goName)
	if k := reitok.Lookup(name); k.IsKeyword() || k.IsReserved() {
		return name + "_"
	}
	return name
}

func reiMethodName(goName string) string {
	return reiFieldName(goName)
}

func sortedMethodSelection(ms *gotypes.MethodSet) []*gotypes.Selection {
	out := make([]*gotypes.Selection, ms.Len())
	for i := 0; i < ms.Len(); i++ {
		out[i] = ms.At(i)
	}
	return out
}
