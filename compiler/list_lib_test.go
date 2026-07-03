package compiler

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestListLibraryAutoShipped proves the `rei.dev/std/list` library is shipped with
// the toolchain: a plain single-file program imports it with NO go.mod, no
// workspace, and no published module — exactly like Go's standard library. The
// compiler resolves the library's interface from embedded source and materializes
// its Go package into the scratch std module so the generated code links and runs.
func TestListLibraryAutoShipped(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.rei")
	src := `
import "rei.dev/std/list"

fn main() -> Unit {
  let xs = list::from_slice([3, 1, 2]);
  let ys = list::map(xs, |n| n * 10);
  print_int(list::foldl(ys, 0, |a, x| a + x) + list::len(list::reverse(xs)))
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// Type-checks + lowers: the import resolves with no project context, and the
	// cross-package ADT lowers to qualified Go with an injected import.
	res := Build(path)
	if res.Bag.HasErrors() {
		t.Fatalf("building a program that imports rei.dev/std/list failed:\n%s", RenderDiagnostics(res))
	}
	for _, want := range []string{`"rei.dev/std/list"`, "list.FromSlice", "list.Foldl"} {
		if !strings.Contains(res.Go, want) {
			t.Errorf("generated Go missing %q:\n%s", want, res.Go)
		}
	}

	// Builds + runs end-to-end through the Go toolchain (materializes the library).
	code, _, err := Run(context.Background(), path)
	if err != nil {
		t.Fatalf("run setup failed: %v", err)
	}
	if code != 0 {
		t.Fatalf("auto-shipped list-library program exited %d, want 0", code)
	}
}
