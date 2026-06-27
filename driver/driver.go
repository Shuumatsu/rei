// Package driver orchestrates a compile: read → lex → parse → check → code
// generation → format, and (for `run`) writing the Go output to a scratch module
// and invoking the Go toolchain. The CLI (cmd/rei) is a thin wrapper over this.
package driver

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"

	"rei.dev/codegen"
	"rei.dev/ffi"
	"rei.dev/sema"
	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/parser"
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

// fileDir is the absolute directory of a source file, the directory FFI resolves
// the file's Go imports from (never the process cwd — REVIEW.md #16). It falls
// back to the file's lexical directory if the path cannot be made absolute.
func fileDir(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Dir(abs)
	}
	return filepath.Dir(path)
}

// Check parses and type-checks a file (no code generation).
func Check(path string) *Result {
	file, mod, bag := load(path)
	if mod == nil || bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	_, _, sbag := sema.CheckModuleConfig(mod, nil, sema.LoadConfig{Dir: fileDir(path), Loader: ffi.NewLoader()})
	bag.Merge(sbag)
	return &Result{File: file, Bag: bag}
}

// Build parses, checks, and generates gofmt-clean Go source.
func Build(path string) *Result {
	file, mod, bag := load(path)
	if mod == nil || bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	info, _, sbag := sema.CheckModuleConfig(mod, nil, sema.LoadConfig{Dir: fileDir(path), Loader: ffi.NewLoader()})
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
// returns the process exit code, or an error for a setup failure. ctx is honored
// so an interrupt cancels the build/exec of the child (REVIEW.md M3). The build
// and exec phases are split (REVIEW.md M4): a generated-Go compile failure is an
// internal compiler bug reported with InternalCompileExitCode, never conflated
// with the user program's own exit code.
func Run(ctx context.Context, path string) (int, *Result, error) {
	res := Build(path)
	if res.Bag.HasErrors() {
		return 1, res, nil
	}

	sc, err := newScratch("rei-run-*")
	if err != nil {
		return 1, res, err
	}
	defer sc.Cleanup()
	dir := sc.Dir

	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(res.Go), 0o644); err != nil {
		return 1, res, err
	}
	mf := &modfile.File{}
	if err := mf.AddModuleStmt("reimain"); err != nil {
		return 1, res, err
	}
	if err := mf.AddGoStmt(goVersion); err != nil {
		return 1, res, err
	}
	if usesStd(res.Go) { // program uses the prelude → wire in the shared std module
		if err := materializeStd(filepath.Join(dir, ".reistd")); err != nil {
			return 1, res, err
		}
		if err := addStdReplace(mf); err != nil {
			return 1, res, err
		}
	}
	gomod, err := mf.Format()
	if err != nil {
		return 1, res, err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), gomod, 0o644); err != nil {
		return 1, res, err
	}

	code, err := buildThenRun(ctx, dir, dir, nil)
	return code, res, err
}

// RenderDiagnostics renders the bag against the source file.
func RenderDiagnostics(r *Result) string {
	if r.Bag.Count() == 0 {
		return ""
	}
	return diag.RenderAll(r.File, r.Bag)
}
