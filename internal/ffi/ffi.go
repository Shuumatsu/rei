// Package ffi loads Go packages with go/packages and surfaces their exports as
// rei signatures via go/types (DYNAMICS.md §6). M11 covers exported functions
// over base types, with the canonical (T, error) → Result<T, Error> marshaling;
// structs, methods, generics, channels, and the full nilable mapping are future
// work. A Go export's leading capital is lower-cased on import (Atoi → atoi).
package ffi

import (
	"fmt"
	gotypes "go/types"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/packages"

	"rei/internal/types"
)

// Wrap describes the boundary marshaling a function's result needs.
type Wrap int

const (
	WrapNone  Wrap = iota // result used as-is
	WrapError             // Go (T, error) → rei Result<T, Error>
)

// FnSig is an imported function surfaced as a rei signature.
type FnSig struct {
	GoName string       // the original exported Go name (e.g. "Atoi")
	Params []types.Type // rei parameter types
	Result types.Type   // rei result type
	Wrap   Wrap         // boundary marshaling
}

// Package is a loaded Go package's surfaced API.
type Package struct {
	Path  string
	Name  string            // the Go package clause name (the call-site identifier)
	Funcs map[string]*FnSig // rei name (lower-cased) → signature
}

// Load loads a Go package by import path and surfaces its exported functions.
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
	out := &Package{Path: path, Name: pkgs[0].Name, Funcs: map[string]*FnSig{}}
	scope := pkgs[0].Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		fn, ok := obj.(*gotypes.Func)
		if !ok {
			continue
		}
		sig, ok := fn.Type().(*gotypes.Signature)
		if !ok || sig.Recv() != nil || sig.Variadic() || sig.TypeParams() != nil {
			continue // skip methods, variadics, generics (M11 scope)
		}
		if rs := mapSignature(name, sig); rs != nil {
			out.Funcs[lowerFirst(name)] = rs
		}
	}
	return out, nil
}

// mapSignature converts a Go function signature to a rei one, or returns nil if
// any part is outside the M11-supported subset.
func mapSignature(goName string, sig *gotypes.Signature) *FnSig {
	params := make([]types.Type, 0, sig.Params().Len())
	for i := 0; i < sig.Params().Len(); i++ {
		t := mapType(sig.Params().At(i).Type())
		if t == nil {
			return nil
		}
		params = append(params, t)
	}
	rs := &FnSig{GoName: goName, Params: params}

	res := sig.Results()
	switch res.Len() {
	case 0:
		rs.Result = types.Unit
	case 1:
		if isError(res.At(0).Type()) {
			rs.Result = errorType()
		} else if t := mapType(res.At(0).Type()); t != nil {
			rs.Result = t
		} else {
			return nil
		}
	case 2:
		// The canonical (T, error) → Result<T, Error>.
		if !isError(res.At(1).Type()) {
			return nil
		}
		t := mapType(res.At(0).Type())
		if t == nil {
			return nil
		}
		rs.Result = &types.Con{Name: "Result", Args: []types.Type{t, errorType()}}
		rs.Wrap = WrapError
	default:
		return nil
	}
	return rs
}

// mapType maps a Go type to a rei base type, or nil if unsupported in M11.
func mapType(t gotypes.Type) types.Type {
	b, ok := t.(*gotypes.Basic)
	if !ok {
		return nil
	}
	switch b.Kind() {
	case gotypes.Int, gotypes.Int64, gotypes.Int32, gotypes.Int16, gotypes.Int8:
		return types.Int
	case gotypes.Uint, gotypes.Uint64, gotypes.Uint32, gotypes.Uint16:
		return types.Int
	case gotypes.Uint8: // byte
		return types.Byte
	case gotypes.Float64, gotypes.Float32:
		return types.Float
	case gotypes.String:
		return types.String
	case gotypes.Bool:
		return types.Bool
	default:
		return nil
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
