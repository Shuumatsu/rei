package compiler

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceBuildsReiDependencyFromSource(t *testing.T) {
	root := t.TempDir()
	astDir := filepath.Join(root, "astlib")
	appDir := filepath.Join(root, "parserlib")
	mustMkdir(t, filepath.Join(astDir, "ast"))
	mustMkdir(t, appDir)

	mustWrite(t, filepath.Join(root, "go.work"), "go 1.26\n\nuse (\n\t./astlib\n\t./parserlib\n)\n")
	mustWrite(t, filepath.Join(astDir, "go.mod"), "module example.com/astlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(astDir, "ast", "package.rei"), `
pub type Point = { x: Int, y: Int }
pub fn sum(p: Point) -> Int { p.x + p.y }
`)

	mustWrite(t, filepath.Join(appDir, "go.mod"), "module example.com/parserlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(appDir, "main.rei"), `
import "example.com/astlib/ast"

fn main() -> Unit {
  let p = ast::Point { x: 20, y: 22 };
  print_int(ast::sum(p))
}
`)

	pr := BuildProject(appDir)
	if ProjectHasErrors(pr) {
		t.Fatalf("workspace source build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if len(pr.depProjects) != 1 || packageImportPath(pr.depProjects[0].Dir) != "example.com/astlib/ast" {
		t.Fatalf("expected one source dependency, got %#v", pr.depProjects)
	}

	code, runPR, err := RunProject(context.Background(), appDir)
	if err != nil {
		t.Fatalf("workspace run setup failed: %v", err)
	}
	if code != 0 || ProjectHasErrors(runPR) {
		t.Fatalf("workspace run failed with code %d:\n%s", code, RenderProjectDiagnostics(runPR))
	}
}

func TestWorkspaceSourceDependencyCycle(t *testing.T) {
	root := t.TempDir()
	aDir := filepath.Join(root, "a")
	bDir := filepath.Join(root, "b")
	mustMkdir(t, aDir)
	mustMkdir(t, bDir)

	mustWrite(t, filepath.Join(root, "go.work"), "go 1.26\n\nuse (\n\t./a\n\t./b\n)\n")
	mustWrite(t, filepath.Join(aDir, "go.mod"), "module example.com/a\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(aDir, "a.rei"), "import \"example.com/b\"\npub fn fa() -> Int { b::fb() }\n")
	mustWrite(t, filepath.Join(bDir, "go.mod"), "module example.com/b\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(bDir, "b.rei"), "import \"example.com/a\"\npub fn fb() -> Int { a::fa() }\n")

	pr := BuildProject(aDir)
	if !ProjectHasErrors(pr) {
		t.Fatal("expected a cross-project import cycle")
	}
	if got := RenderProjectDiagnostics(pr); !strings.Contains(got, "workspace import cycle") {
		t.Fatalf("expected workspace cycle diagnostic, got:\n%s", got)
	}
}
