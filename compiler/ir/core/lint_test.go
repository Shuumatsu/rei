package core_test

import (
	"strings"
	"testing"

	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/ir/types"
)

// testEnv is a minimal LintEnv: a set of known "Ty.Variant" constructor keys.
type testEnv struct{ variants map[string]bool }

func (e testEnv) VariantExists(cr core.ConRef) bool {
	return e.variants[cr.Ty+"."+cr.Variant]
}

// VariantCount counts the keys recorded for cr's owning type.
func (e testEnv) VariantCount(cr core.ConRef) int {
	n := 0
	for k := range e.variants {
		if strings.HasPrefix(k, cr.Ty+".") {
			n++
		}
	}
	return n
}

func intLit(v uint64) *core.Lit {
	return &core.Lit{Typed: core.Typed{T: types.Int}, Value: core.IntValue(v)}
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
				Init: intLit(42),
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

// TestLintCatchesViolations: unresolved symbol, nil type, and unknown constructor
// are each reported. There is no "unsolved metavariable" case to test: ir/types has
// no such form, so CORE_IR.md §3.1's invariant (4) is structural (§2.2.1).
func TestLintCatchesViolations(t *testing.T) {
	adt := &types.Con{Name: "Color"}
	body := &core.Block{
		Typed: core.Typed{T: types.Unit},
		Stmts: []core.Stmt{
			// unresolved symbol kind
			&core.ExprStmt{X: &core.Var{Typed: core.Typed{T: types.Int}, Sym: core.Symbol{Name: "y"}}},
			// nil principal type
			&core.ExprStmt{X: &core.Var{Sym: core.Symbol{Name: "z", Kind: core.SymLocal}}},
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
		"unknown variant",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected a violation mentioning %q; got:\n%s", want, joined)
		}
	}
}

// TestLintElidedTyArgsAllowed: an elided type-argument vector is well-formed
// (CORE_IR.md §2.3) — it is how "let Go infer the instantiation" is recorded, and
// it replaces the residual unsolved metavariable the vector used to carry.
func TestLintElidedTyArgsAllowed(t *testing.T) {
	// id(42) with the instantiation left to Go — the call's own type is solved (Int).
	call := &core.App{
		Typed:  core.Typed{T: types.Int},
		Fn:     &core.Var{Typed: core.Typed{T: &types.Fn{Params: []types.Type{types.Int}, Result: types.Int}}, Sym: core.Symbol{Name: "id", Kind: core.SymTopFn}},
		Args:   []core.Expr{intLit(42)},
		TyArgs: core.Elided,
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

// TestLintRejectsImmutableAssign: `let x = 1; x = 2` writes to an imm binding, which
// mut(lv) forbids (CORE_IR.md §3.4). Go has no immutable reference, so nothing downstream
// would catch this — Lint is the only place it can be caught.
func TestLintRejectsImmutableAssign(t *testing.T) {
	x := core.Symbol{Name: "x", Kind: core.SymLocal}
	xref := func() *core.Var { return &core.Var{Typed: core.Typed{T: types.Int}, Sym: x} }
	body := &core.Block{
		Typed: core.Typed{T: types.Int},
		Stmts: []core.Stmt{
			&core.Let{Pat: &core.BindPat{Typed: core.Typed{T: types.Int}, Name: "x"}, Init: intLit(1)},
			&core.Assign{LValue: xref(), Value: intLit(2)},
		},
		Result: xref(),
	}
	errs := core.Lint(mod1(body), testEnv{})
	if !hasErr(errs, "not a mutable place") {
		t.Fatalf("want a mutable-place violation, got %v", errs)
	}
	// The same module with `let mut x` is clean: the tier is what decides it.
	body.Stmts[0].(*core.Let).Mut = true
	if errs := core.Lint(mod1(body), testEnv{}); len(errs) != 0 {
		t.Fatalf("let mut should lint clean, got %v", errs)
	}
}

// TestLintRejectsRefutableLet: a literal pattern cannot fail-safely bind, and translate
// panics on one (CORE_IR.md §3.5, §4.2.3) — so Lint must decide it.
func TestLintRejectsRefutableLet(t *testing.T) {
	body := &core.Block{
		Typed: core.Typed{T: types.Int},
		Stmts: []core.Stmt{
			&core.Let{
				Pat:  &core.LitPat{Typed: core.Typed{T: types.Int}, Value: core.IntValue(1)},
				Init: intLit(1),
			},
		},
		Result: intLit(0),
	}
	if errs := core.Lint(mod1(body), testEnv{}); !hasErr(errs, "refutable pattern") {
		t.Fatalf("want a refutable-pattern violation, got %v", errs)
	}
}

// TestLintRejectsNonLValue: only the l-value grammar of CORE_IR.md §1.3 may sit left of an
// assign.
func TestLintRejectsNonLValue(t *testing.T) {
	body := &core.Block{
		Typed:  core.Typed{T: types.Int},
		Stmts:  []core.Stmt{&core.Assign{LValue: intLit(1), Value: intLit(2)}},
		Result: intLit(0),
	}
	if errs := core.Lint(mod1(body), testEnv{}); !hasErr(errs, "not an l-value") {
		t.Fatalf("want an l-value violation, got %v", errs)
	}
}

// mod1 wraps a body as the sole declaration of a module.
func mod1(body *core.Block) *core.Module {
	return &core.Module{Path: "m", Decls: []core.Decl{
		&core.FnDecl{Stem: "m", Name: "f", Result: types.Int, Body: body},
	}}
}

func hasErr(errs []error, substr string) bool {
	for _, e := range errs {
		if strings.Contains(e.Error(), substr) {
			return true
		}
	}
	return false
}
