package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestProjectTestFilesAreExcludedFromNormalBuild proves `*_test.rei` files are part
// of their package (MODULES.md §7) but excluded from a normal build: a directory is
// ONE package, so the `_test.rei` file is a sibling whose declarations appear only
// when the package is built in test mode (BuildProjectTests), not in a normal build.
func TestProjectTestFilesAreExcludedFromNormalBuild(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), "module example.com/lib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(dir, "lib.rei"), "pub fn value() -> Int { 1 }\n")
	mustWrite(t, filepath.Join(dir, "lib_test.rei"), "pub fn run_all() -> String { if lib::value() == 1 { \"\" } else { \"bad\" } }\n")

	prod := BuildProject(dir)
	if ProjectHasErrors(prod) {
		t.Fatalf("normal build failed:\n%s", RenderProjectDiagnostics(prod))
	}
	if len(prod.Modules) != 1 || prod.Modules[0].Name != "lib" {
		t.Fatalf("normal build modules = %v, want only [lib]", moduleNames(prod))
	}
	if strings.Contains(prod.Modules[0].Go, "run_all") {
		t.Fatalf("normal build included the _test.rei declarations:\n%s", prod.Modules[0].Go)
	}

	tests := BuildProjectTests(dir)
	if ProjectHasErrors(tests) {
		t.Fatalf("test build failed:\n%s", RenderProjectDiagnostics(tests))
	}
	if len(tests.Modules) != 1 || tests.Modules[0].Name != "lib" {
		t.Fatalf("test build modules = %v, want only [lib]", moduleNames(tests))
	}
	if !strings.Contains(tests.Modules[0].Go, "run_all") {
		t.Fatalf("test build excluded the _test.rei declarations:\n%s", tests.Modules[0].Go)
	}
}

func moduleNames(pr *ProjectResult) []string {
	names := make([]string, len(pr.Modules))
	for i, m := range pr.Modules {
		names[i] = m.Name
	}
	return names
}
