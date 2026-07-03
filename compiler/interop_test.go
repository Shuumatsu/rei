package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestPreludeTypeSharedAcrossIndependentLibraries is the definitive check for
// the cross-library question: two libraries built independently (separate Go
// modules, never aware of each other), both using std Option, are consumed by a
// third project that passes an Option produced by library A into a function from
// library B. It compiles only because both libraries' Option resolve — through
// the shared rei.dev/std import path — to the SAME Go type in the consumer's
// build. (Under the old per-package inlining this would be a type error.)
func TestPreludeTypeSharedAcrossIndependentLibraries(t *testing.T) {
	root := t.TempDir()

	// Two independent libraries, each its own Go module, each using Option.
	libA := buildLib(t, root, "a", "boxa",
		"pub fn make(n: Int) -> Option<Int> {\n  Some(n)\n}\n")
	libB := buildLib(t, root, "b", "boxb",
		"pub fn read(o: Option<Int>) -> Int {\n  match o {\n    .Some(v) -> v,\n    .None    -> 0\n  }\n}\n")

	// A consumer that depends on both and moves an Option from A into B.
	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\n"+
			"require example.com/a v0.0.0\nrequire example.com/b v0.0.0\nrequire rei.dev/std v0.0.0\n\n"+
			"replace example.com/a => "+libA+"\nreplace example.com/b => "+libB+"\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "main.rei"),
		"import \"example.com/a/boxa\"\nimport \"example.com/b/boxb\"\n\n"+
			"fn main() -> Unit {\n  print_int(boxb::read(boxa::make(7)))\n}\n")

	appPR := BuildProject(app)
	if ProjectHasErrors(appPR) {
		t.Fatalf("consumer failed to type-check against both libraries:\n%s", RenderProjectDiagnostics(appPR))
	}
	var mainGo string
	for _, m := range appPR.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)

	// Materialize the one shared std and compile everything together. Success
	// means A's Option and B's Option are the same Go type.
	if err := materializeStd(filepath.Join(app, ".reistd")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("two independent libraries' Option types are incompatible:\n%v\n%s", err, out)
	}
}

// buildLib compiles a one-module library (Go module example.com/<mod>, package
// <pkg>) from src, writes its compiled Go + .d.rei into a published directory,
// and returns that directory.
func buildLib(t *testing.T, root, mod, pkg, src string) string {
	t.Helper()
	srcDir := filepath.Join(root, mod+"src")
	mustMkdir(t, filepath.Join(srcDir, pkg))
	mustWrite(t, filepath.Join(srcDir, "go.mod"), "module example.com/"+mod+"\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(srcDir, pkg, "package.rei"), src)

	pr := BuildProject(filepath.Join(srcDir, pkg))
	if ProjectHasErrors(pr) {
		t.Fatalf("library %q failed to build:\n%s", mod, RenderProjectDiagnostics(pr))
	}
	var mb *ModuleBuild
	for _, m := range pr.Modules {
		if m.Name == pkg {
			mb = m
		}
	}
	if mb == nil {
		t.Fatalf("library %q: module %q not found", mod, pkg)
	}

	pub := filepath.Join(root, mod+"pub")
	mustMkdir(t, filepath.Join(pub, pkg))
	// A published rei library depends on the shared std like any Go dependency.
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/"+mod+"\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n")
	mustWrite(t, filepath.Join(pub, pkg, pkg+".go"), mb.Go)
	mustWrite(t, filepath.Join(pub, pkg, pkg+".d.rei"), mb.DRei)
	return pub
}
