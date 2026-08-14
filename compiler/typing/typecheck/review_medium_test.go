package typecheck

import (
	"rei.dev/compiler/ir/iface"
	"strings"
	"sync"
	"testing"

	"rei.dev/compiler/syntax/parser"
)

// Tests for the typecheck Medium/Low review findings:
//   M1 — structural satisfaction is pure (a partial match leaks no inference meta)
//   M2 — the prelude and imported interfaces are not shared mutably across checkers
//   M3 — exhaustiveness is deferred until the scrutinee type is solved
//   L1 — redundant/unreachable match arms are warned

// --- M1: structural satisfaction is a pure admissibility check ----------------

// TestSatisfiesPureNoLeak: a value that PARTIALLY satisfies a generic interface
// (its first method fixes the interface's type argument, a later method then
// mismatches) must be rejected WITHOUT leaving the expected interface's inference
// metavariable bound. The diagnostic is the witness: a leaked binding would render
// the expected type as `Pair<Int>` (the half-solved value); a pure check leaves it
// unsolved, so it renders as `Pair<?N>`.
func TestSatisfiesPureNoLeak(t *testing.T) {
	src := "interface Pair<a> { fn fst(&self) -> a\n fn snd(&self) -> a }\n" +
		"type S = MkS(Int)\n" +
		"impl S { fn fst(&self) -> Int { match self { .MkS(x) -> x } }\n" +
		" fn snd(&self) -> Bool { true } }\n" +
		"fn want(p: Pair<b>) -> Int { 0 }\n" +
		"fn f() -> Int { want(S::MkS(1)) }"
	got := checkSrc(t, src)
	if got == "" {
		t.Fatalf("S should NOT satisfy Pair<b> (snd is Bool, not b)")
	}
	if strings.Contains(got, "Pair<Int>") {
		t.Errorf("partial structural match leaked a:=Int into the expected meta: %q", got)
	}
	if !strings.Contains(got, "Pair<?") {
		t.Errorf("expected the interface arg to remain an unsolved meta, got: %q", got)
	}
}

// TestSatisfiesStillAccepts: a clean satisfier still type-checks (the trial commits
// the inferred interface argument on success).
func TestSatisfiesStillAccepts(t *testing.T) {
	src := "interface Pair<a> { fn fst(&self) -> a\n fn snd(&self) -> a }\n" +
		"type T = MkT(Int)\n" +
		"impl T { fn fst(&self) -> Int { match self { .MkT(x) -> x } }\n" +
		" fn snd(&self) -> Int { 2 } }\n" +
		"fn want(p: Pair<b>) -> Int { 0 }\n" +
		"fn f() -> Int { want(T::MkT(1)) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("T satisfies Pair at Int and should type-check, got: %q", got)
	}
}

// --- M2: shared definitions are immutable across checkers (race-clean) ---------

// TestConcurrentCheckRaceClean runs many checks concurrently — standalone modules
// (which all share the process-wide prelude) and importers of one published
// interface (shared by every importer). With the prelude and the published
// interface deep-copied on registration/import, no checker can mutate another's
// view; `go test -race` must stay clean.
func TestConcurrentCheckRaceClean(t *testing.T) {
	lib := ifaceFromSrc(t, `
pub type Color = Red | Green | Blue derive(Eq)
pub type Box<a> = { item: a }
impl Box { fn get(self) -> a { self.item } }
pub fn ident(x: a) -> a { x }
`)
	deps := map[string]*iface.Module{"rei.test/lib": lib}

	standalone := "type Opt = N | S(Int)\n" +
		"fn f(o: Opt) -> Int { match o { .N -> 0, .S(n) -> n } }\n" +
		"fn g() -> Result<Int, Error> { Ok(1) }"
	importer := "import \"rei.test/lib\"\n" +
		"fn h() -> Int { lib.ident(7) }\n" +
		"fn k(c: lib::Color) -> Int { match c { .Red -> 0, .Green -> 1, .Blue -> 2 } }"

	var wg sync.WaitGroup
	for range 32 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			mod, pbag := parser.Parse(standalone)
			if pbag.HasErrors() {
				t.Errorf("standalone parse errors: %v", pbag.All())
				return
			}
			if _, bag := Check(mod); bag.HasErrors() {
				t.Errorf("standalone check errors: %v", bag.All())
			}
		}()
		go func() {
			defer wg.Done()
			mod, pbag := parser.Parse(importer)
			if pbag.HasErrors() {
				t.Errorf("importer parse errors: %v", pbag.All())
				return
			}
			if _, _, bag := CheckModule(mod, deps); bag.HasErrors() {
				t.Errorf("importer check errors: %v", bag.All())
			}
		}()
	}
	wg.Wait()
}

// TestPreludeNotMutatedAcrossChecks: checking a module does not corrupt the shared
// prelude for the next check. Two sequential checks of a clean Option/Result
// program must both succeed (a leaked mutation would surface on the second).
func TestPreludeNotMutatedAcrossChecks(t *testing.T) {
	src := "fn f() -> Option<Int> { Some(1) }\nfn g() -> Result<Int, Error> { Ok(2) }"
	for i := range 3 {
		if got := checkSrc(t, src); got != "" {
			t.Fatalf("iteration %d: prelude program should type-check, got: %q", i, got)
		}
	}
}

// --- M3: exhaustiveness deferred until the scrutinee is solved ----------------

// TestExhaustivenessAfterLateUnification: the scrutinee's type is an unsolved meta
// at the match; it is pinned to Bool only by a LATER use. Deferring exhaustiveness
// until the body unifies lets the wildcard-covered match be accepted instead of
// being judged against an open meta.
func TestExhaustivenessAfterLateUnification(t *testing.T) {
	src := "fn mk() -> a { mk() }\n" +
		"fn consume(b: Bool) -> Int { 0 }\n" +
		"fn f() -> Int { let x = mk();\n let r = match x { _ -> 0 };\n consume(x) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("a wildcard match whose scrutinee is pinned later should type-check, got: %q", got)
	}
}

// TestMatchOnUndeterminedType: if the scrutinee never resolves to a concrete head,
// its constructor set is unknown, so coverage cannot be decided — report it
// precisely rather than silently accepting a match on an unknown type.
func TestMatchOnUndeterminedType(t *testing.T) {
	src := "fn mk() -> a { mk() }\nfn f() -> Int { let x = mk();\n match x { _ -> 0 } }"
	if got := checkSrc(t, src); !strings.Contains(got, "cannot determine the type") {
		t.Errorf("expected a 'cannot determine the type' error, got: %q", got)
	}
}

// --- L1: redundant/unreachable match arms are warned --------------------------

// TestUnreachableWildcardArm: a 2-constructor type fully covered by its
// constructors makes a trailing `_` unreachable; warn (not error).
func TestUnreachableWildcardArm(t *testing.T) {
	src := "type Switch = On | Off\n" +
		"fn f(s: Switch) -> Int { match s { .On -> 1, .Off -> 2, _ -> 3 } }"
	if got := checkSrc(t, src); got != "" {
		t.Fatalf("a fully-covered match with a dead `_` is still well-typed (warning only), got error: %q", got)
	}
	if got := checkWarnings(t, src); !strings.Contains(got, "unreachable") {
		t.Errorf("expected an unreachable-arm warning for the dead `_`, got: %q", got)
	}
}

// TestNeededWildcardNotWarned: a wildcard that covers a still-missing case (here
// an open Int scrutinee) is needed and must NOT warn.
func TestNeededWildcardNotWarned(t *testing.T) {
	src := "fn f(n: Int) -> Int { match n { 1 -> 1, 2 -> 2, _ -> 0 } }"
	if got := checkSrc(t, src); got != "" {
		t.Fatalf("needed-wildcard match should type-check, got error: %q", got)
	}
	if got := checkWarnings(t, src); got != "" {
		t.Errorf("a needed wildcard must not warn, got: %q", got)
	}
}

// TestDuplicateConstructorArmWarned: a second arm for a constructor already matched
// by an earlier arm is unreachable.
func TestDuplicateConstructorArmWarned(t *testing.T) {
	src := "type Color = Red | Green | Blue\n" +
		"fn f(c: Color) -> Int { match c { .Red -> 1, .Green -> 2, .Blue -> 3, .Red -> 9 } }"
	if got := checkWarnings(t, src); !strings.Contains(got, "unreachable") {
		t.Errorf("expected the duplicate .Red arm to be warned unreachable, got: %q", got)
	}
}

// TestExhaustiveNoSpuriousWarn: an ordinary exhaustive match with no redundancy
// produces no warning.
func TestExhaustiveNoSpuriousWarn(t *testing.T) {
	src := "type Color = Red | Green | Blue\n" +
		"fn f(c: Color) -> Int { match c { .Red -> 1, .Green -> 2, .Blue -> 3 } }"
	if got := checkWarnings(t, src); got != "" {
		t.Errorf("a clean exhaustive match must not warn, got: %q", got)
	}
}

// TestGuardedArmNotWarned: a guarded arm may fail at runtime, so it is neither
// reported as unreachable nor allowed to shadow a later arm.
func TestGuardedArmNotWarned(t *testing.T) {
	src := "type Color = Red | Green | Blue\n" +
		"fn f(c: Color, g: Bool) -> Int { match c { .Red if g -> 1, .Red -> 2, .Green -> 3, .Blue -> 4 } }"
	if got := checkWarnings(t, src); got != "" {
		t.Errorf("a guarded arm must not trigger an unreachable warning, got: %q", got)
	}
}

// TestExhaustivenessArityMismatchNoPanic: a constructor pattern with MORE
// sub-patterns than the constructor has fields must be reported as an arity
// error, not crash the usefulness/exhaustiveness checker. Regression for a
// fuzz-discovered (FuzzCheck) index-out-of-range in `useful`: the query's
// sub-pattern columns were built from the pattern's arity while the column
// types were built from the constructor's arity, so an over-arity pattern left
// the query longer than colTypes and a later recursion indexed past it.
func TestExhaustivenessArityMismatchNoPanic(t *testing.T) {
	// `A(0)` supplies one field to the nullary constructor A. (The duplicate
	// variant is itself reported; the point is the checker must not panic.)
	src := "type S = A | A\nfn a(s: S) -> A { match s { A(0) -> 0 } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "expects 0 field(s), found 1") {
		t.Errorf("expected a constructor-arity error, got: %q", got)
	}
}

// TestExhaustivenessUnderArityStillPads: the symmetric under-arity case (fewer
// sub-patterns than fields) must also remain well-formed and report the arity
// error without panicking.
func TestExhaustivenessUnderArityStillPads(t *testing.T) {
	src := "type Pair = P(Int, Int)\nfn f(p: Pair) -> Int { match p { P(x) -> x } }"
	got := checkSrc(t, src)
	if !strings.Contains(got, "expects 2 field(s), found 1") {
		t.Errorf("expected a constructor-arity error, got: %q", got)
	}
}
