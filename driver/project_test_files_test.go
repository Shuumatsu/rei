package driver

import (
	"path/filepath"
	"testing"
)

func TestProjectTestFilesAreExcludedFromNormalBuild(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), "module example.com/lib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(dir, "lib.rei"), "pub fn value() -> Int { 1 }\n")
	mustWrite(t, filepath.Join(dir, "lib_test.rei"), "import \"lib\"\npub fn run_all() -> String { if lib.value() == 1 { \"\" } else { \"bad\" } }\n")

	prod := BuildProject(dir)
	if ProjectHasErrors(prod) {
		t.Fatalf("normal build failed:\n%s", RenderProjectDiagnostics(prod))
	}
	if len(prod.Modules) != 1 || prod.Modules[0].Name != "lib" {
		t.Fatalf("normal build modules = %v, want only lib", moduleNames(prod))
	}

	tests := BuildProjectTests(dir)
	if ProjectHasErrors(tests) {
		t.Fatalf("test build failed:\n%s", RenderProjectDiagnostics(tests))
	}
	if got := moduleNames(tests); len(got) != 2 || got[0] != "lib" || got[1] != "lib_test" {
		t.Fatalf("test build modules = %v, want [lib lib_test]", got)
	}
}

func moduleNames(pr *ProjectResult) []string {
	names := make([]string, len(pr.Modules))
	for i, m := range pr.Modules {
		names[i] = m.Name
	}
	return names
}
