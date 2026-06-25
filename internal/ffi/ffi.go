// Package ffi loads Go packages with go/packages and surfaces their exports as
// rei signatures via go/types (DYNAMICS.md §6). It maps Go's exported functions,
// constants, variables, and named types (with their methods) to rei: the full
// numeric width set, strings/bools, slices and maps (zero-copy — a rei List<T> is
// a Go []T and Map<K,V> a Go map[K]V), pointers (→ Option<&T>), multi-return
// tuples, function types, named/defined types (→ nominal pkg.T with their method
// sets), and the canonical (T, error) → Result / bare error → Result<Unit, Error>
// marshaling. A Go export's leading capital is lower-cased on import (Atoi → atoi);
// codegen maps it back. Generics, channels, and the dynamic boundary follow.
package ffi

import (
	"fmt"
	gotypes "go/types"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/packages"

	"rei/internal/types"
)

// FnSig is an imported function or method surfaced as a rei signature. All
// boundary marshaling is derivable from the rei Param/Result types, so codegen
// needs no separate plan. A Go generic function carries its type variables and
// their bounds (translated from the Go constraints); Vars is empty for the
// monomorphic case.
type FnSig struct {
	GoName string                      // the original exported Go name (e.g. "Atoi")
	Params []types.Type                // rei parameter types
	Result types.Type                  // rei result type
	Vars   []*types.Var                // type variables (Go type parameters), if generic
	Bounds map[*types.Var][]*types.Con // per-variable constraints, from Go's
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

// Load loads a Go package by import path and surfaces its exported API.
func Load(path string) (*Package, error) {
	cfg := &packages.Config{Mode: packages.NeedName | packages.NeedTypes}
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
			if !ok || sig.Recv() != nil || sig.Variadic() {
				continue // variadics handled later
			}
			if rs := out.mapSignature(name, sig); rs != nil {
				out.Funcs[lowerFirst(name)] = rs
			}
		case *gotypes.Const, *gotypes.Var:
			// A surfaced constant or package var, referenced as `pkg.name`.
			if t := out.mapType(obj.Type()); t != nil {
				out.Values[lowerFirst(name)] = &ValueSig{GoName: name, Type: t}
			}
		}
	}
	return out, nil
}

// mapSignature converts a Go function signature to a rei one, or nil if any part
// has no rei representation. A generic function's type parameters become rei type
// variables and their Go constraints become rei bounds; an unrepresentable
// constraint (a `~T`/union type set, or a method interface not yet surfaced) makes
// the whole function opaque.
func (p *Package) mapSignature(goName string, sig *gotypes.Signature) *FnSig {
	var vars []*types.Var
	bounds := map[*types.Var][]*types.Con{}
	if tpl := sig.TypeParams(); tpl != nil {
		p.tparams = map[*gotypes.TypeParam]*types.Var{}
		defer func() { p.tparams = nil }()
		for i := 0; i < tpl.Len(); i++ {
			v := &types.Var{Name: lowerFirst(tpl.At(i).Obj().Name())}
			vars = append(vars, v)
			p.tparams[tpl.At(i)] = v
		}
		for i := 0; i < tpl.Len(); i++ {
			b, ok := mapConstraint(tpl.At(i).Constraint())
			if !ok {
				return nil
			}
			if len(b) > 0 {
				bounds[vars[i]] = b
			}
		}
	}
	params := make([]types.Type, 0, sig.Params().Len())
	for i := 0; i < sig.Params().Len(); i++ {
		t := p.mapType(sig.Params().At(i).Type())
		if t == nil {
			return nil
		}
		params = append(params, t)
	}
	result := p.mapResults(sig.Results())
	if result == nil {
		return nil
	}
	return &FnSig{GoName: goName, Params: params, Result: result, Vars: vars, Bounds: bounds}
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
	for i := 0; i < res.Len(); i++ {
		t := p.mapType(res.At(i).Type())
		if t == nil {
			return nil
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
// Slices/arrays/maps map structurally (a rei List<T> is a Go []T, a Map<K,V> a Go
// map[K]V — zero-copy). Each Go numeric width maps to its own rei type. A named
// type surfaces as a nominal pkg.T (with its methods). nil means "unrepresentable"
// — surfaced as a clear error, never a silent miscompile.
func (p *Package) mapType(t gotypes.Type) types.Type {
	switch t := gotypes.Unalias(t).(type) { // resolve `any` and other type aliases
	case *gotypes.Basic:
		return mapBasic(t)
	case *gotypes.Slice:
		if el := p.mapType(t.Elem()); el != nil {
			return &types.Con{Name: "List", Args: []types.Type{el}}
		}
	case *gotypes.Array:
		if el := p.mapType(t.Elem()); el != nil {
			return &types.Con{Name: "List", Args: []types.Type{el}}
		}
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
	// The pointer method set includes both value- and pointer-receiver methods.
	ms := gotypes.NewMethodSet(gotypes.NewPointer(n))
	for i := 0; i < ms.Len(); i++ {
		m, ok := ms.At(i).Obj().(*gotypes.Func)
		if !ok || !m.Exported() {
			continue
		}
		msig, ok := m.Type().(*gotypes.Signature)
		if !ok || msig.Variadic() || msig.TypeParams() != nil {
			continue
		}
		if rs := p.mapSignature(m.Name(), msig); rs != nil {
			ft.Methods[lowerFirst(m.Name())] = rs
		}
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
	for i := 0; i < sig.Params().Len(); i++ {
		t := p.mapType(sig.Params().At(i).Type())
		if t == nil {
			return nil
		}
		params = append(params, t)
	}
	result := types.Type(types.Unit)
	if res.Len() == 1 {
		if result = p.mapType(res.At(0).Type()); result == nil {
			return nil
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
