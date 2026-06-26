// Package driver orchestrates a compile: read → lex → parse → check → code
// generation → format, and (for `run`) writing the Go output to a scratch module
// and invoking the Go toolchain. The CLI (cmd/rei) is a thin wrapper over this.
package driver

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/parser"
	"rei/internal/codegen"
	"rei/internal/sema"
)

// Result holds everything a CLI command needs after a compile stage.
type Result struct {
	File *source.File
	Bag  *diag.Bag
	Go   string // generated Go source (empty if a stage before codegen failed)
}

// load reads and parses a file. mod is nil only when the file cannot be read.
func load(path string) (*source.File, *ast.Module, *diag.Bag) {
	bag := &diag.Bag{}
	src, err := os.ReadFile(path)
	if err != nil {
		bag.Errorf(token.Pos{}, "%v", err)
		return source.New(path, ""), nil, bag
	}
	file := source.New(path, string(src))
	mod, pbag := parser.Parse(file.Src)
	bag.Merge(pbag)
	return file, mod, bag
}

// Check parses and type-checks a file (no code generation).
func Check(path string) *Result {
	file, mod, bag := load(path)
	if mod == nil || bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	_, sbag := sema.Check(mod)
	bag.Merge(sbag)
	return &Result{File: file, Bag: bag}
}

// Build parses, checks, and generates gofmt-clean Go source.
func Build(path string) *Result {
	file, mod, bag := load(path)
	if mod == nil || bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	info, sbag := sema.Check(mod)
	bag.Merge(sbag)
	if bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	goSrc, err := codegen.Emit(path, mod, info)
	if err != nil {
		bag.Errorf(token.Pos{}, "%v", err)
	}
	return &Result{File: file, Bag: bag, Go: goSrc}
}

// Run builds a file and executes it with the Go toolchain, forwarding stdio. It
// returns the process exit code, or an error for a setup failure.
func Run(path string) (int, *Result, error) {
	res := Build(path)
	if res.Bag.HasErrors() {
		return 1, res, nil
	}

	dir, err := os.MkdirTemp("", "rei-run-*")
	if err != nil {
		return 1, res, err
	}
	defer os.RemoveAll(dir)

	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(res.Go), 0o644); err != nil {
		return 1, res, err
	}
	gomod := "module reimain\n\ngo 1.26\n"
	if usesStd(res.Go) { // program uses the prelude → wire in the shared std module
		if err := materializeStd(filepath.Join(dir, ".reistd")); err != nil {
			return 1, res, err
		}
		gomod = withStdReplace(gomod)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		return 1, res, err
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), res, nil
		}
		return 1, res, err
	}
	return 0, res, nil
}

// RenderDiagnostics renders the bag against the source file.
func RenderDiagnostics(r *Result) string {
	if r.Bag.Count() == 0 {
		return ""
	}
	return diag.RenderAll(r.File, r.Bag)
}
