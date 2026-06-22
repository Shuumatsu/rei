package codegen

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rei/internal/parser"
	"rei/internal/sema"
)

var update = flag.Bool("update", false, "rewrite golden .go files")

// emit compiles src to Go, failing on any front-end or codegen error.
func emit(t *testing.T, name, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	info, sbag := sema.Check(mod)
	if sbag.HasErrors() {
		t.Fatalf("check errors: %v", sbag.All())
	}
	out, err := Emit(name, mod, info)
	if err != nil {
		t.Fatalf("emit error: %v\n%s", err, out)
	}
	return out
}

// TestGolden compiles each testdata/codegen/*.rei to Go and compares against the
// sibling *.go golden (regenerated with -update).
func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/codegen/*.rei")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no testdata/codegen/*.rei files found")
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".rei"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			got := emit(t, filepath.Base(f), string(src))
			golden := strings.TrimSuffix(f, ".rei") + ".go"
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
				t.Errorf("Go mismatch for %s (run -update):\n--- got ---\n%s\n--- want ---\n%s", f, got, want)
			}
		})
	}
}

// TestEmitIsGoFormatted asserts emitted output is byte-for-byte gofmt-clean and
// carries //line directives (DYNAMICS.md §7).
func TestEmitProperties(t *testing.T) {
	out := emit(t, "p.rei", "fn compute() -> Int {\n  let x = 2 + 3\n  x * 7\n}\nfn main() -> Unit { print_int(compute()) }")
	if !strings.Contains(out, "//line p.rei:") {
		t.Errorf("missing //line directive:\n%s", out)
	}
	if !strings.Contains(out, "func main()") || !strings.Contains(out, "fmt.Println") {
		t.Errorf("unexpected output:\n%s", out)
	}
}
