package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFIVariadicFmtRuns proves REVIEW.md #18 end to end: importing "fmt" surfaces
// its variadic functions (previously silently dropped), and calling them with
// ORDINARY arguments type-checks, compiles, and RUNS. Variadics are a call-site
// feature (DYNAMICS §6): each trailing arg is emitted directly into the native Go
// variadic call — `fmt.Println("a", "b")`, no list, no `xs...`. Mixed concrete
// types (Int/String/Bool) coerce into the `...any` element (Dynamic) because Go
// auto-boxes every value to `any`; zero trailing args also work.
func TestFFIVariadicFmtRuns(t *testing.T) {
	app := t.TempDir()
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "main.rei"), `import "fmt"

fn main() -> Unit {
  let _ = fmt.println("hello");
  let _ = fmt.println("a", "b");
  let _ = fmt.println(1, "two", true);
  let _ = fmt.println();
  let _ = fmt.printf("n=%d\n", 7);
}
`)
	pr := BuildProject(app)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed (variadic fmt did not surface/typecheck):\n%s", RenderProjectDiagnostics(pr))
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
	// Trailing args must be emitted directly into the native Go variadic call —
	// fmt.Println("a", "b") — never spread with xs...
	if !strings.Contains(mainGo, `fmt.Println("a", "b")`) {
		t.Fatalf("emitted Go did not emit direct variadic args:\n%s", mainGo)
	}
	if strings.Contains(mainGo, "...)") {
		t.Fatalf("variadic fmt call must not spread with xs...:\n%s", mainGo)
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
		t.Fatalf("run failed: %v\n%s\n--- main.go ---\n%s", err, out, mainGo)
	}
	got := string(out)
	want := "hello\na b\n1 two true\n\nn=7\n"
	if got != want {
		t.Fatalf("variadic fmt output mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

// TestFFIOpaqueWithReason proves REVIEW.md #19: a Go function with an
// unrepresentable parameter no longer drops the WHOLE function with the misleading
// "package has no exported function". The package imports successfully; a sibling
// with a representable signature is callable; and calling the opaque one yields a
// precise diagnostic naming the offending parameter and type.
func TestFFIOpaqueWithReason(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.com/app\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), `package gop

// Good is fully representable in rei.
func Good(n int) int { return n + 1 }

// Bad has a uintptr parameter, which has no safe rei type → opaque-with-reason.
func Bad(p uintptr, n int) int { return int(p) + n }
`)

	// First: the import succeeds and the supported sibling alone builds clean.
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn main() -> Unit {
  print_int(gop.good(41))
}
`)
	if pr := BuildProject(app); ProjectHasErrors(pr) {
		t.Fatalf("import with an opaque sibling should still succeed and let the supported function build:\n%s",
			RenderProjectDiagnostics(pr))
	}

	// Then: calling the opaque function yields the precise reason, not "no exported
	// function".
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn main() -> Unit {
  print_int(gop.bad(0, 1))
}
`)
	pr := BuildProject(app)
	if !ProjectHasErrors(pr) {
		t.Fatal("calling an opaque function should be an error")
	}
	msg := RenderProjectDiagnostics(pr)
	if !strings.Contains(msg, "cannot call gop.bad") {
		t.Fatalf("expected a precise 'cannot call gop.bad' diagnostic, got:\n%s", msg)
	}
	if !strings.Contains(msg, "parameter 1") || !strings.Contains(msg, "uintptr") {
		t.Fatalf("diagnostic should name the offending parameter/type, got:\n%s", msg)
	}
	if strings.Contains(msg, "has no exported function") {
		t.Fatalf("regressed to the misleading 'has no exported function' message:\n%s", msg)
	}
}
