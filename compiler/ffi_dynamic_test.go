package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFIDynamicDowncast exercises the dynamic boundary (DYNAMICS.md §6): a Go
// `any` surfaces as rei Dynamic, and `as<T>(d)` recovers the concrete type as
// Option<T> (Some on a match, None otherwise). It builds, compiles, and runs.
func TestFFIDynamicDowncast(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), `package gop

// Box returns an any: an int when asInt, otherwise a string. rei sees Dynamic.
func Box(asInt bool) any {
	if asInt {
		return 42
	}
	return "hi"
}
`)
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn as_int(d: Dynamic) -> Int {
  match as<Int>(d) { Some(n) -> n, None -> -1 }
}

fn main() -> Unit {
  print_int(as_int(gop.box(true)));
  print_int(as_int(gop.box(false)))
}
`)

	// FFI resolves the local Go package from the project directory the driver
	// threads down (REVIEW.md #16), not the process cwd — no os.Chdir needed.
	pr := BuildProject(app)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	var mainGo string
	for _, m := range pr.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	if err := materializeStd(filepath.Join(app, ".reistd")); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := "42\n-1" // as<Int>(42)→Some(42); as<Int>("hi")→None→-1
	if got != want {
		t.Fatalf("dynamic downcast mismatch:\ngot:\n%s\nwant:\n%s\n--- main.go ---\n%s", got, want, mainGo)
	}
}
