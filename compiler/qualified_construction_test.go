package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedModuleQualifiedConstruction(t *testing.T) {
	root := t.TempDir()

	libSrc := filepath.Join(root, "libsrc")
	mustMkdir(t, filepath.Join(libSrc, "syntax"))
	mustWrite(t, filepath.Join(libSrc, "go.mod"), "module example.com/syntax\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(libSrc, "syntax", "package.rei"), `
pub type Point = { x: Int, y: Int }
pub type Shape = Rect { width: Int, height: Int } | Empty
`)
	libPR := BuildProject(filepath.Join(libSrc, "syntax"))
	if ProjectHasErrors(libPR) {
		t.Fatalf("library build failed:\n%s", RenderProjectDiagnostics(libPR))
	}

	pub := filepath.Join(root, "pub")
	mustMkdir(t, filepath.Join(pub, "syntax"))
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/syntax\n\ngo 1.26\n")
	for _, m := range libPR.Modules {
		mustWrite(t, filepath.Join(pub, "syntax", "syntax.go"), m.Go)
		mustWrite(t, filepath.Join(pub, "syntax", "syntax.d.rei"), m.DRei)
	}

	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire example.com/syntax v0.0.0\nreplace example.com/syntax => ../pub\n")
	mustWrite(t, filepath.Join(app, "main.rei"), `
import "example.com/syntax/syntax"

fn area(s: syntax::Shape) -> Int {
  match s {
    syntax::Shape::Rect { width, height } -> width * height,
    syntax::Shape::Empty -> 0
  }
}

fn main() -> Unit {
  let p = syntax::Point { x: 2, y: 3 };
  let s = syntax::Shape::Rect { width: p.x, height: p.y };
  print_int(area(s))
}
`)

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
	for _, want := range []string{"syntax.Point{", "syntax.ShapeRect{", "case syntax.ShapeRect"} {
		if !strings.Contains(mainGo, want) {
			t.Errorf("generated Go missing %q:\n%s", want, mainGo)
		}
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("assembled program failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "6" {
		t.Fatalf("unexpected output: %q", out)
	}
}
