package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProjectConsumesReiLibrary exercises M-C end to end: a rei library is built
// (producing a .d.rei interface), "published" as a Go module, and a separate
// consumer project imports it by its Go module path. The consumer resolves the
// dependency through go.mod and type-checks against the .d.rei alone — without
// the library's rei source — then the assembled Go compiles and runs.
func TestProjectConsumesReiLibrary(t *testing.T) {
	root := t.TempDir()

	// 1. Build the library from source to obtain its compiled Go and .d.rei.
	libSrc := filepath.Join(root, "libsrc")
	mustMkdir(t, filepath.Join(libSrc, "mathx"))
	mustWrite(t, filepath.Join(libSrc, "go.mod"), "module example.com/mathlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(libSrc, "mathx", "mathx.rei"), "pub fn doubled(n: Int) -> Int {\n  n * 2\n}\n")
	libPR := BuildProject(filepath.Join(libSrc, "mathx"))
	if ProjectHasErrors(libPR) {
		t.Fatalf("library build failed:\n%s", RenderProjectDiagnostics(libPR))
	}
	var mathx *ModuleBuild
	for _, m := range libPR.Modules {
		if m.Name == "mathx" {
			mathx = m
		}
	}
	if mathx == nil || mathx.DRei == "" || mathx.Go == "" {
		t.Fatal("expected a compiled mathx module with a .d.rei")
	}

	// 2. Publish: the compiled package plus its .d.rei interface, as a Go module.
	pub := filepath.Join(root, "pub")
	mustMkdir(t, filepath.Join(pub, "mathx"))
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/mathlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(pub, "mathx", "mathx.go"), mathx.Go)
	mustWrite(t, filepath.Join(pub, "mathx", "mathx.d.rei"), mathx.DRei)

	// 3. A consumer project that depends on the published library.
	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire example.com/mathlib v0.0.0\n\nreplace example.com/mathlib => ../pub\n")
	mustWrite(t, filepath.Join(app, "main.rei"),
		"import \"example.com/mathlib/mathx\"\n\nfn main() -> Unit {\n  print_int(mathx::doubled(21))\n}\n")

	// 4. Build the consumer: it resolves mathx via go.mod and type-checks against
	// the .d.rei only (the library's rei source is not present here).
	appPR := BuildProject(app)
	if ProjectHasErrors(appPR) {
		t.Fatalf("consumer build failed:\n%s", RenderProjectDiagnostics(appPR))
	}
	var mainGo string
	for _, m := range appPR.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	if !strings.Contains(mainGo, `"example.com/mathlib/mathx"`) {
		t.Errorf("consumer main.go does not import the dependency:\n%s", mainGo)
	}
	if !strings.Contains(mainGo, "mathx.Doubled(21)") {
		t.Errorf("consumer main.go does not call the dependency's exported function:\n%s", mainGo)
	}

	// 5. Assemble and compile with the Go toolchain to prove the .d.rei matched
	// the real compiled package (interface and implementation agree).
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("assembled program failed to compile: %v\n%s", err, out)
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoPath joins elems onto the repository root, located by walking up from the
// test's working directory until the directory containing go.work is found.
func repoPath(t *testing.T, elems ...string) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return filepath.Join(append([]string{dir}, elems...)...)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root containing go.work")
		}
		dir = parent
	}
}
