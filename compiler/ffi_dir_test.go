package compiler

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// TestFFIResolvesWithoutCwd proves REVIEW.md #16: a project-local Go FFI package
// resolves from the project directory the driver threads down, NOT the ambient
// process cwd. The test process chdir's into an UNRELATED directory before the
// build, so a build that still secretly read os.Getwd() would fail to find the
// local Go package. It then compiles and runs the assembled program end to end.
func TestFFIResolvesWithoutCwd(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), `package gop

// Double is a project-local Go function importable only when go/packages resolves
// from the project directory — never the process cwd.
func Double(n int) int { return n * 2 }
`)
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn main() -> Unit {
  print_int(gop.double(21))
}
`)

	// Move the process cwd somewhere with NO knowledge of `app`. A build that read
	// ambient cwd would now fail to resolve example.com/app/gop.
	elsewhere := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(orig)
	if err := os.Chdir(elsewhere); err != nil {
		t.Fatal(err)
	}

	pr := BuildProject(app)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed (FFI did not resolve from the project dir):\n%s",
			RenderProjectDiagnostics(pr))
	}

	var mainGo string
	for _, m := range pr.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	if mainGo == "" {
		t.Fatal("no main module emitted")
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run failed: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "42" {
		t.Fatalf("got %q, want %q", got, "42")
	}
}

// TestScratchGoModDeduplicatesStdReplace proves REVIEW.md #17: a project whose own
// go.mod ALREADY replaces rei.dev/std no longer yields a go.mod with a duplicate
// `replace rei.dev/std` (which the toolchain rejects with "conflicting
// replacements"). The std wiring AddReplace's over the project's directive, so the
// assembled module file has exactly one rei.dev/std replacement and parses cleanly.
func TestScratchGoModDeduplicatesStdReplace(t *testing.T) {
	dir := t.TempDir()
	// The project go.mod already carries a (stale) replace for rei.dev/std.
	mustWrite(t, filepath.Join(dir, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./vendor/std\n")

	mf, err := scratchModFile(dir)
	if err != nil {
		t.Fatalf("scratchModFile: %v", err)
	}
	if err := addStdReplace(mf); err != nil {
		t.Fatalf("addStdReplace: %v", err)
	}
	data, err := mf.Format()
	if err != nil {
		t.Fatalf("format: %v", err)
	}

	// The toolchain's own parser must accept it (the original bug produced a file
	// modfile.Parse rejects with "conflicting replacements for rei.dev/std").
	parsed, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		t.Fatalf("assembled go.mod is invalid:\n%s\nerror: %v", data, err)
	}
	n := 0
	for _, r := range parsed.Replace {
		if r.Old.Path == stdModulePath {
			n++
			if got := r.New.Path; got != "./.reistd" {
				t.Fatalf("rei.dev/std replace target = %q, want ./.reistd", got)
			}
		}
	}
	if n != 1 {
		t.Fatalf("found %d `replace rei.dev/std` directives, want exactly 1:\n%s", n, data)
	}
}

// TestRunProjectWithPreexistingStdReplace is the end-to-end form of #17: a project
// that itself replaces rei.dev/std and uses the prelude builds and runs without the
// "conflicting replacements" rejection. It exercises the full RunProject path.
func TestRunProjectWithPreexistingStdReplace(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./vendor/std\n")
	// `Some(...)` pulls in the rei.dev/std prelude, so the std module is wired in
	// via the scratch go.mod's replace — colliding with the project's own unless
	// modfile de-duplicates.
	mustWrite(t, filepath.Join(dir, "main.rei"), `fn unwrap(o: Option<Int>) -> Int {
  match o {
    Some(n) -> n,
    None -> -1
  }
}

fn main() -> Unit {
  print_int(unwrap(Some(7)))
}
`)

	code, pr, err := RunProject(context.Background(), dir)
	if err != nil {
		t.Fatalf("RunProject error: %v", err)
	}
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
}
