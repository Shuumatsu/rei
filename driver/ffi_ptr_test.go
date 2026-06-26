package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFIPointerMarshaling exercises the nil boundary (DYNAMICS.md §6) against a
// real local Go package: *T → Option<&T> (nil → None) and (*T, error) →
// Result<&T, Error> (err → Err; a nil pointer with a nil error becomes Err, never
// a leaked nil). It builds the rei program, compiles the assembled Go, and runs
// it, asserting every Some/None and Ok/Err path. Building runs with the project as
// the working directory, exactly as the `rei` CLI is used.
func TestFFIPointerMarshaling(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), `package gop

import "errors"

// GetPtr returns a pointer (Option<&Int> in rei) — nil exercises the None path.
func GetPtr(present bool) *int {
	if present {
		n := 42
		return &n
	}
	return nil
}

// TryPtr returns (*int, error) — exercises Result<&Int, Error> Ok/Err.
func TryPtr(ok bool) (*int, error) {
	if ok {
		n := 7
		return &n, nil
	}
	return nil, errors.New("nope")
}

// NilNil returns (nil, nil): a meaningless pointer with no error. The compiler
// surfaces this faithfully as (None, None) — no nil leaks, and (unlike a forced
// Result) the value and error stay independent.
func NilNil() (*int, error) { return nil, nil }
`)
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn show_opt(o: Option<&Int>) -> Int {
  match o { Some(p) -> *p, None -> -1 }
}

// A Go (*int, error) surfaces as (Option<&Int>, Option<Error>); result.from_go
// folds it to a Result, leaving the pointer's own Option intact.
fn show_res(pair: (Option<&Int>, Option<Error>)) -> Int {
  match result.from_go(pair) {
    Err(_)  -> -1
    Ok(opt) -> match opt { Some(p) -> *p, None -> -2 }
  }
}

fn main() -> Unit {
  print_int(show_opt(gop.getPtr(true)))
  print_int(show_opt(gop.getPtr(false)))
  print_int(show_res(gop.tryPtr(true)))
  print_int(show_res(gop.tryPtr(false)))
  print_int(show_res(gop.nilNil()))
}
`)

	// FFI resolves the local Go package via go/packages from the working dir, so
	// build with the project as cwd (as the CLI does). Restore cwd afterward.
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(orig)
	if err := os.Chdir(app); err != nil {
		t.Fatal(err)
	}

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
	want := "42\n-1\n7\n-1\n-2" // Some(42); None; Ok(7); Err; (nil,nil)→Ok(None), faithfully distinct
	if got != want {
		t.Fatalf("pointer marshaling mismatch:\ngot:\n%s\nwant:\n%s\n--- main.go ---\n%s", got, want, mainGo)
	}
}
