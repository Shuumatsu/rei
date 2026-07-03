package compiler

import (
	"strings"
	"testing"
)

// TestCrossFileSameNameFunctionsKeepDistinctSignatures guards a regression where
// two `pub fn`s of the same name in different files of one package had their
// signatures cross-wired: a package-wide, bare-name-keyed signature table merged
// the per-file infos and collapsed them, so codegen emitted one function with the
// other's type parameters and parameter/result types. In the core pipeline each
// file is checked and elaborated by its own checker (a per-file resolved model),
// and file stems qualify the emitted Go names — so there is no shared table to
// collide and each function keeps its own signature.
func TestCrossFileSameNameFunctionsKeepDistinctSignatures(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir+"/go.mod", "module example.com/xw\n\ngo 1.26\n")
	mustWrite(t, dir+"/a.rei", "pub fn dup(x: Int) -> Int { x }\n")
	mustWrite(t, dir+"/b.rei", "pub fn dup(xs: Slice<a>, ys: Slice<a>) -> Slice<a> { xs }\n")

	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if len(pr.Modules) != 1 {
		t.Fatalf("expected one module, got %d", len(pr.Modules))
	}
	got := pr.Modules[0].Go

	// a::dup is Int -> Int (non-generic); b::dup is generic over a.
	if !strings.Contains(got, "func a_dup(x int) int") {
		t.Errorf("a::dup lost its own signature (expected `func a_dup(x int) int`):\n%s", got)
	}
	if !strings.Contains(got, "func b_dup[A any](xs []A, ys []A) []A") {
		t.Errorf("b::dup lost its own signature (expected the generic form):\n%s", got)
	}
	// The bug's fingerprint: a_dup carrying b_dup's generic signature.
	if strings.Contains(got, "func a_dup[A any]") {
		t.Errorf("a::dup was cross-wired with b::dup's signature:\n%s", got)
	}
}
