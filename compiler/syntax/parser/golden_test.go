package parser

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/compiler/syntax/ast"
)

var update = flag.Bool("update", false, "rewrite golden .sexp files")

// TestGolden parses every testdata/parse/*.rei file and compares the printed AST
// against the sibling *.sexp golden, regenerating goldens under -update.
func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/parse/*.rei")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no testdata/parse/*.rei files found")
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".rei"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			mod, bag := Parse(string(src))
			if bag.HasErrors() {
				t.Fatalf("parse errors in %s:\n%v", f, bag.All())
			}
			got := ast.Print(mod)
			golden := strings.TrimSuffix(f, ".rei") + ".sexp"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("missing golden (run -update): %v", err)
			}
			if got != string(want) {
				t.Errorf("AST mismatch for %s (run -update to accept):\n--- got ---\n%s\n--- want ---\n%s", f, got, want)
			}
		})
	}
}
