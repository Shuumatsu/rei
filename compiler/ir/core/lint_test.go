package core_test

import (
	"strings"
	"testing"

	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/typing/types"
)

// testEnv is a minimal LintEnv: a set of known "Ty.Variant" constructor keys.
type testEnv struct{ variants map[string]bool }

func (e testEnv) VariantExists(cr core.ConRef) bool {
	return e.variants[cr.Ty+"."+cr.Variant]
}

func intLit(v string) *core.Lit {
	return &core.Lit{Typed: core.Typed{T: types.Int}, Kind: core.LitInt, Text: v}
}

// TestLintCleanModule: a fully-typed, resolved module has no violations.
func TestLintCleanModule(t *testing.T) {
	// fn answer() -> Int { let x = 42; x }
	x := core.Symbol{Name: "x", Kind: core.SymLocal}
	body := &core.Block{
		Typed: core.Typed{T: types.Int},
		Stmts: []core.Stmt{
			&core.Let{
				Pat:  &core.BindPat{Typed: core.Typed{T: types.Int}, Name: "x"},
				Init: intLit("42"),
			},
		},
		Result: &core.Var{Typed: core.Typed{T: types.Int}, Sym: x},
	}
	mod := &core.Module{
		Path: "m",
		Decls: []core.Decl{
			&core.FnDecl{Stem: "m", Export: core.External, Name: "answer", Result: types.Int, Body: body},
		},
	}
	if errs := core.Lint(mod, testEnv{}); len(errs) != 0 {
		t.Fatalf("clean module should lint clean, got %d: %v", len(errs), errs)
	}
}

// TestLintCatchesViolations: unresolved symbol, nil type, unsolved metavariable,
// and unknown constructor are each reported.
func TestLintCatchesViolations(t *testing.T) {
	adt := &types.Con{Name: "Color"}
	body := &core.Block{
		Typed: core.Typed{T: types.Unit},
		Stmts: []core.Stmt{
			// unresolved symbol kind
			&core.ExprStmt{X: &core.Var{Typed: core.Typed{T: types.Int}, Sym: core.Symbol{Name: "y"}}},
			// nil principal type
			&core.ExprStmt{X: &core.Var{Sym: core.Symbol{Name: "z", Kind: core.SymLocal}}},
			// unsolved metavariable on a principal type
			&core.ExprStmt{X: &core.Lit{Typed: core.Typed{T: &types.Meta{ID: 1}}, Kind: core.LitInt, Text: "0"}},
			// constructor naming an unknown variant
			&core.ExprStmt{X: &core.Con{Typed: core.Typed{T: adt}, Con: core.ConRef{Ty: "Color", Variant: "Mauve"}}},
		},
	}
	mod := &core.Module{
		Path: "m",
		Decls: []core.Decl{
			&core.FnDecl{Stem: "m", Name: "f", Result: types.Unit, Body: body},
		},
	}
	errs := core.Lint(mod, testEnv{variants: map[string]bool{"Color.Red": true}})
	joined := errsString(errs)
	for _, want := range []string{
		"unresolved symbol kind",
		"nil type",
		"unsolved metavariable",
		"unknown variant",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected a violation mentioning %q; got:\n%s", want, joined)
		}
	}
}

// TestLintResidualMetaInTyArgsAllowed: an unsolved metavariable inside an
// App.TyArgs vector is permitted (translate drops it and lets Go infer); only a
// principal-type meta is a violation.
func TestLintResidualMetaInTyArgsAllowed(t *testing.T) {
	// id(42) with an unsolved TyArg — the call's own type is solved (Int).
	call := &core.App{
		Typed:  core.Typed{T: types.Int},
		Fn:     &core.Var{Typed: core.Typed{T: &types.Fn{Params: []types.Type{types.Int}, Result: types.Int}}, Sym: core.Symbol{Name: "id", Kind: core.SymTopFn}},
		Args:   []core.Expr{intLit("42")},
		TyArgs: []types.Type{&types.Meta{ID: 7}}, // residual — allowed
	}
	mod := &core.Module{
		Path: "m",
		Decls: []core.Decl{
			&core.FnDecl{Stem: "m", Name: "g", Result: types.Int, Body: &core.Block{Typed: core.Typed{T: types.Int}, Result: call}},
		},
	}
	if errs := core.Lint(mod, testEnv{}); len(errs) != 0 {
		t.Fatalf("residual meta in TyArgs must not fail lint, got %d: %v", len(errs), errs)
	}
}

func errsString(errs []error) string {
	parts := make([]string, len(errs))
	for i, e := range errs {
		parts[i] = e.Error()
	}
	return strings.Join(parts, "\n")
}
