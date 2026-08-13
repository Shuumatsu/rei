// Package compiler is the rei compiler's public API — it orchestrates a compile: read → parse → check → elaborate → core
// → translate → format, and (for `run`) writing the Go output to a scratch module
// and invoking the Go toolchain. The CLI (cmd/rei) is a thin wrapper over this.
package compiler

import (
	"context"
	"os"
	"path/filepath"

	"rei.dev/compiler/backend/codegen"
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/source"
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/ffi"
	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/ir/elaborate"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/typing/typecheck"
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
	_, _, sbag := typecheck.CheckModuleConfig(mod, nil, typecheck.LoadConfig{Dir: fileDir(path), Loader: ffi.NewLoader()})
	bag.Merge(sbag)
	return &Result{File: file, Bag: bag}
}

// Build parses, checks, elaborates to the typed core IR, and translates that to
// gofmt-clean Go source (docs/spec/ELABORATION.md, docs/spec/CODEGEN.md). The core
// pipeline is the sole backend.
func Build(path string) *Result {
	file, mod, bag := load(path)
	if mod == nil || bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	cm, lerr, sbag := elaborate.ElaborateConfig(mod, typecheck.LoadConfig{Dir: fileDir(path), Loader: ffi.NewLoader()})
	bag.Merge(sbag)
	if bag.HasErrors() {
		return &Result{File: file, Bag: bag}
	}
	if lerr != nil {
		bag.Errorf(token.Pos{}, "%v", lerr)
		return &Result{File: file, Bag: bag}
	}
	goSrc, err := codegen.Translate(cm, corePkgName(cm))
	if err != nil {
		bag.Errorf(token.Pos{}, "%v", err)
	}
	return &Result{File: file, Bag: bag, Go: goSrc}
}

// corePkgName is the Go package for a translated core module: `main` iff it defines
// a `main` function, else the neutral `reiout`.
func corePkgName(cm *core.Module) string {
	for _, d := range cm.Decls {
		if fn, ok := d.(*core.FnDecl); ok && fn.Name == "main" {
			return "main"
		}
	}
	return "reiout"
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
	mf, err := baseModFile("reimain")
	if err != nil {
		return 1, res, err
	}
	if err := writeScratchMod(dir, mf, res.Go); err != nil {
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
