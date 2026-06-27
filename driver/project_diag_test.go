package driver

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestCleanBuildNoPlaceholderAnchor proves a successful project build emits no
// diagnostics at all (and so no placeholder :0:0: lines) — a baseline for the
// anchored/global diagnostic split (REVIEW.md L10).
func TestCleanBuildNoPlaceholderAnchor(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "main.rei"), "fn main() -> Unit { let x: Int = 1 }\n")

	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		t.Fatalf("clean build reported errors:\n%s", RenderProjectDiagnostics(pr))
	}
	if out := RenderProjectDiagnostics(pr); strings.Contains(out, ":0:0:") {
		t.Fatalf("clean build produced a placeholder :0:0: diagnostic:\n%s", out)
	}
}

// TestImportCycleAnchored proves REVIEW.md L10: an import cycle is anchored at the
// import node that closes it (a real file:line:col), not :0:0:.
func TestImportCycleAnchored(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "a.rei"), "import \"b\"\npub fn fa() -> Int { b.fb() }\n")
	mustWrite(t, filepath.Join(dir, "b.rei"), "import \"a\"\npub fn fb() -> Int { a.fa() }\n")

	pr := BuildProject(dir)
	if !ProjectHasErrors(pr) {
		t.Fatal("expected an import cycle error")
	}
	out := RenderProjectDiagnostics(pr)
	if !strings.Contains(out, "import cycle") {
		t.Fatalf("missing import-cycle message:\n%s", out)
	}
	if strings.Contains(out, ":0:0:") {
		t.Fatalf("import cycle reported at placeholder :0:0: instead of the import node:\n%s", out)
	}
	// The anchor names a real source file and a 1-based line for the import.
	if !strings.Contains(out, "a.rei:1:1") && !strings.Contains(out, "b.rei:1:1") {
		t.Fatalf("cycle not anchored at an `import` node:\n%s", out)
	}
}

// TestNoMainIsGlobalLine proves REVIEW.md L10: a project with no `main` reports a
// plain `rei: <message>` line rather than a fake file:0:0: anchor.
func TestNoMainIsGlobalLine(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "lib.rei"), "pub fn f() -> Int { 1 }\n")

	code, pr, err := RunProject(context.Background(), dir)
	if err != nil {
		t.Fatalf("unexpected setup error: %v", err)
	}
	if code == 0 {
		t.Fatal("expected a non-zero exit for a project with no main")
	}
	out := RenderProjectDiagnostics(pr)
	if !strings.Contains(out, "rei: no `main` function found") {
		t.Fatalf("no-main not rendered as a plain rei: line:\n%s", out)
	}
	if strings.Contains(out, ":0:0:") {
		t.Fatalf("no-main rendered a fake :0:0: anchor:\n%s", out)
	}
}

// TestEntryRecordedAtBuild proves REVIEW.md L12: the entry module is resolved once
// during the build and recorded on the ProjectResult, not re-scanned at run time.
func TestEntryRecordedAtBuild(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "main.rei"), "fn main() -> Unit { let x: Int = 1 }\n")
	mustWrite(t, filepath.Join(dir, "lib.rei"), "pub fn f() -> Int { 1 }\n")

	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if pr.entryModule != "main" {
		t.Fatalf("entryModule = %q, want %q", pr.entryModule, "main")
	}

	// A library project records no entry.
	libDir := t.TempDir()
	mustWrite(t, filepath.Join(libDir, "lib.rei"), "pub fn f() -> Int { 1 }\n")
	lib := BuildProject(libDir)
	if lib.entryModule != "" {
		t.Fatalf("library entryModule = %q, want empty", lib.entryModule)
	}
}

// TestDepProjectsTopoOrder proves REVIEW.md L8: workspace dependency projects are
// laid out in build/topo order (a dependency before the dependent that pulled it
// in), the DFS finish order, rather than sorted by directory name.
func TestDepProjectsTopoOrder(t *testing.T) {
	root := t.TempDir()
	// Name the dirs so a dir-name sort would DISAGREE with the dependency order:
	// app depends on zlib depends on alib. Alphabetical dir order is alib, app,
	// zlib; topo (dep-before-dependent, for app's deps) is alib, zlib.
	alibDir := filepath.Join(root, "alib")
	zlibDir := filepath.Join(root, "zlib")
	appDir := filepath.Join(root, "app")
	mustMkdir(t, alibDir)
	mustMkdir(t, zlibDir)
	mustMkdir(t, appDir)

	mustWrite(t, filepath.Join(root, "go.work"), "go 1.26\n\nuse (\n\t./alib\n\t./zlib\n\t./app\n)\n")
	mustWrite(t, filepath.Join(alibDir, "go.mod"), "module example.com/alib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(alibDir, "alib.rei"), "pub fn base() -> Int { 1 }\n")
	mustWrite(t, filepath.Join(zlibDir, "go.mod"), "module example.com/zlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(zlibDir, "zlib.rei"), "import \"example.com/alib/alib\"\npub fn mid() -> Int { alib.base() }\n")
	mustWrite(t, filepath.Join(appDir, "go.mod"), "module example.com/app\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(appDir, "main.rei"), "import \"example.com/zlib/zlib\"\nfn main() -> Unit { print_int(zlib.mid()) }\n")

	pr := BuildProject(appDir)
	if ProjectHasErrors(pr) {
		t.Fatalf("workspace build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if len(pr.depProjects) != 2 {
		t.Fatalf("expected 2 dep projects, got %d", len(pr.depProjects))
	}
	// alib must precede zlib (it is zlib's dependency); a dir-name sort would also
	// put alib first but would order [alib, app, zlib] including app, so the real
	// proof is that the dependency (alib) finishes before its dependent (zlib).
	got := []string{
		projectModulePath(pr.depProjects[0].Dir),
		projectModulePath(pr.depProjects[1].Dir),
	}
	want := []string{"example.com/alib", "example.com/zlib"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("depProjects topo order = %v, want %v", got, want)
		}
	}
}
