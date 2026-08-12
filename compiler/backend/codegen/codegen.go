// Package codegen translates the typed core IR (syntax/core, produced by
// elaborate.Elaborate) into Go source — the ⟦·⟧ half of docs/spec/DYNAMICS.md §1. The
// entry point is Translate (translate.go), a total fold over core; there is no
// surface-AST walker and no typecheck.Info side-table input. It builds a real Go syntax
// tree (go/ast) and prints it with go/format, so the output is gofmt-clean and
// go/printer supplies exactly the parentheses each expression requires.
//
// Generated code does not carry `//line` directives: Go compiler errors and
// runtime panics report positions in the generated `.go`, not the originating
// `.rei`. (Front-end diagnostics still point at `.rei` source via internal/diag.)
package codegen

import (
	"fmt"
	goast "go/ast"
	gotoken "go/token"
	"strings"
	"unicode"

	types "rei.dev/compiler/typing/types"
)

// unreachable reports a codegen invariant violation — a state that core.Lint and
// the type checker are supposed to make impossible (an unhandled node kind, a
// pattern in a context the classifier never routes it to, a resolved type naming
// no declaration). Translate is a total fold over lint-clean core: it cannot fail
// on a well-typed program, so such a state is a compiler bug, not a user-program
// error. Callers `panic(unreachable(...))` so Go sees a terminating statement.
func unreachable(format string, args ...any) string {
	return "codegen: unreachable: " + fmt.Sprintf(format, args...)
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

// placeValue emits a single already-built Go value into the given tail placement.
func placeValue(place placement, v goast.Expr) goast.Stmt {
	switch {
	case place.assignTo != "":
		return &goast.AssignStmt{Lhs: []goast.Expr{ident(place.assignTo)}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{v}}
	case place.bare:
		return &goast.ExprStmt{X: v}
	default:
		return ret(v)
	}
}

// isReturn reports whether the placement is the default `return v` form.
func (p placement) isReturn() bool { return p.assignTo == "" && !p.bare }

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

// allResolved reports whether every type is fully solved (no unbound unification
// variable remains), so it can be emitted as a concrete Go type argument.
func allResolved(ts []types.Type) bool {
	for _, t := range ts {
		if hasUnboundMeta(t) {
			return false
		}
	}
	return true
}

func hasUnboundMeta(t types.Type) bool {
	switch t := types.Force(t).(type) {
	case *types.Meta:
		return true // Force returns a bare *Meta only when it is unbound
	case *types.Con:
		for _, a := range t.Args {
			if hasUnboundMeta(a) {
				return true
			}
		}
	case *types.Fn:
		for _, p := range t.Params {
			if hasUnboundMeta(p) {
				return true
			}
		}
		return hasUnboundMeta(t.Result)
	case *types.Ref:
		return hasUnboundMeta(t.Elem)
	case *types.Tuple:
		for _, el := range t.Elems {
			if hasUnboundMeta(el) {
				return true
			}
		}
	}
	return false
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
	case "Uint8":
		return ident("uint8"), true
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

// isSliceType reports whether t is the builtin Slice<…> (Go []T). References over
// it are codegen no-ops (Go slice headers already alias their backing array).
func isSliceType(t types.Type) bool {
	con, ok := types.Force(t).(*types.Con)
	return ok && con.Name == "Slice"
}

// tupleName is the generated struct name for an n-ary tuple.
func tupleName(n int) string { return fmt.Sprintf("Tuple%d", n) }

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
