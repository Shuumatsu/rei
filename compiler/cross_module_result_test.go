package compiler

import (
	"context"
	"path/filepath"
	"testing"
)

func TestWorkspaceConsumerMatchesResultFromSourceDependency(t *testing.T) {
	root := t.TempDir()
	errorsDir := filepath.Join(root, "errors")
	lib := filepath.Join(root, "lib")
	app := filepath.Join(root, "app")
	mustMkdir(t, filepath.Join(errorsDir, "errors"))
	mustMkdir(t, filepath.Join(lib, "lib"))
	mustMkdir(t, app)

	mustWrite(t, filepath.Join(root, "go.work"), "go 1.26\n\nuse (\n\t./errors\n\t./lib\n\t./app\n)\n")
	mustWrite(t, filepath.Join(errorsDir, "go.mod"), "module example.com/result-errors\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(errorsDir, "errors", "package.rei"), `
pub type Failure = { message: String }
`)
	mustWrite(t, filepath.Join(lib, "go.mod"), "module example.com/result-lib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(lib, "lib", "package.rei"), `
import "example.com/result-errors/errors"

pub fn answer() -> Result<Int, errors::Failure> {
  Ok(42)
}
`)
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.com/result-app\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "main.rei"), `
import "example.com/result-lib/lib"

fn main() -> Unit {
  match lib::answer() {
    .Ok(value) -> print_int(value),
    .Err(_) -> print_int(0)
  }
}
`)

	code, project, err := RunProject(context.Background(), app)
	if err != nil {
		t.Fatalf("run setup failed: %v", err)
	}
	if code != 0 || ProjectHasErrors(project) {
		t.Fatalf("run failed with code %d:\n%s", code, RenderProjectDiagnostics(project))
	}
}
