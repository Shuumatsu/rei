package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFIExportToGo exercises the export direction (DYNAMICS.md §6): a Go program
// calls a rei `pub fn` returning Result<Int, Error> and folds it to idiomatic
// (int, error) with the Go-side bridge goffi.ToGo — the mirror of rei's
// result.from_go. The rei function keeps its Result signature (so rei→rei calls
// are unaffected); folding is the caller's explicit, library-level choice.
func TestFFIExportToGo(t *testing.T) {
	root := t.TempDir()
	lib := buildLib(t, root, "parselib", "parse",
		"import \"strconv\"\n\npub fn parse(s: String) -> Result<Int, Error> {\n  result::from_go(strconv::atoi(s))\n}\n")

	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\n"+
			"require example.com/parselib v0.0.0\nrequire rei.dev/std v0.0.0\n\n"+
			"replace example.com/parselib => "+lib+"\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "main.go"), `package main

import (
	"fmt"

	"example.com/parselib/parse"
	"rei.dev/std/goffi"
)

func main() {
	if n, err := goffi.ToGo[int](parse.Parse("42")); err != nil {
		fmt.Println("err")
	} else {
		fmt.Println(n)
	}
	if _, err := goffi.ToGo[int](parse.Parse("xyz")); err != nil {
		fmt.Println("err")
	} else {
		fmt.Println("ok")
	}
}
`)
	if err := materializeStd(filepath.Join(app, ".reistd")); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("export run failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := "42\nerr" // ToGo(Ok(42)) → (42, nil); ToGo(Err) → (0, err)
	if got != want {
		t.Fatalf("export mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
