package compiler

// The shared rei standard-library module. Generated code aliases/imports its
// packages (rei.dev/std/option, …) so the prelude types are a single shared Go
// type across every compiled rei package and library. For `rei run` it is
// materialized into the scratch module and wired in via a local replace; a
// published program would depend on it as an ordinary Go module.

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"rei.dev/compiler/backend/codegen"
	"rei.dev/compiler/stdlib"
	"rei.dev/compiler/typing/elaborate"
)

// stdModulePath is the Go module path of the shared rei standard library; it must
// match codegen's stdModulePath so imports/aliases resolve.
const stdModulePath = "rei.dev/std"

// goVersion is the single Go language version every scratch/std/workspace module
// file declares. Centralized (REVIEW.md M7) so the emitted modules stay uniform.
// It is 1.27 because the code generator emits real generic methods (Go 1.27+), the
// lowering of a rei generic method on a type (CODEGEN.md §3); an older language
// version rejects them ("generic method requires go1.27 or later").
const goVersion = "1.27"

// stdFile is one file of the materialized std module: its path relative to the
// module root and its content.
type stdFile struct {
	rel  string // path under the std module dir (e.g. "option/option.go")
	data []byte
}

// stdArtifact caches the checked+emitted std module so it is built once per process
// rather than re-checked and re-emitted on every run (REVIEW.md L15). The std
// modules are fixed and deterministic, so the byte content is stable; only the
// final writes to a per-run scratch dir vary. computeStd populates files (or err).
var stdArtifact struct {
	once  sync.Once
	files []stdFile
	err   error
}

// computeStd checks and emits the whole standard library into an in-memory file
// set. It runs at most once per process (guarded by stdArtifact.once); subsequent
// materializations reuse the cached bytes.
func computeStd() ([]stdFile, error) {
	stdArtifact.once.Do(func() {
		stdMod, err := newModFile(stdModulePath)
		if err != nil {
			stdArtifact.err = err
			return
		}
		files := []stdFile{{rel: "go.mod", data: stdMod}}
		for _, m := range stdlib.Modules() {
			cm, err, bag := elaborate.ElaborateBootstrap(m.AST, nil)
			if bag.HasErrors() {
				stdArtifact.err = fmt.Errorf("internal: stdlib module %q failed to type-check", m.Name)
				return
			}
			if err != nil {
				stdArtifact.err = err
				return
			}
			goSrc, err := codegen.Translate(cm, m.Name)
			if err != nil {
				stdArtifact.err = err
				return
			}
			files = append(files, stdFile{rel: filepath.Join(m.Name, m.Name+".go"), data: []byte(goSrc)})
		}
		// Shipped libraries (rei.dev/std/list, …): checked WITH the prelude (they use
		// Option/Slice) and emitted as subpackages of the shared std module, so a
		// program's `import "rei.dev/std/list"` links against the materialized package.
		for _, lib := range stdlib.Libraries() {
			cm, err, bag := elaborate.Elaborate(lib.AST)
			if bag.HasErrors() {
				stdArtifact.err = fmt.Errorf("internal: stdlib library %q failed to type-check", lib.ImportPath)
				return
			}
			if err != nil {
				stdArtifact.err = err
				return
			}
			goSrc, err := codegen.Translate(cm, lib.Name)
			if err != nil {
				stdArtifact.err = err
				return
			}
			files = append(files, stdFile{rel: filepath.Join(lib.Name, lib.Name+".go"), data: []byte(goSrc)})
		}
		// The Go-side FFI bridge (export direction): lets Go code fold a rei Result
		// to/from its idiomatic (T, error). Authored in Go because it returns Go's
		// native multi-value, which rei cannot express — the mirror of the rei-side
		// result.from_go (FFI.md).
		files = append(files, stdFile{rel: filepath.Join("goffi", "goffi.go"), data: []byte(goffiSrc)})
		files = append(files, stdFile{rel: filepath.Join("tuple", "tuple.go"), data: []byte(stdTupleSrc())})
		stdArtifact.files = files
	})
	return stdArtifact.files, stdArtifact.err
}

// materializeStd writes the shared standard-library module into dir: each stdlib
// module compiled to its own Go package, plus a go.mod. The checked+emitted content
// is computed once per process and cached (REVIEW.md L15); this call only writes
// the cached bytes into the per-run scratch dir.
func materializeStd(dir string) error {
	return MaterializeStd(dir)
}

func MaterializeStd(dir string) error {
	files, err := computeStd()
	if err != nil {
		return err
	}
	for _, f := range files {
		dst := filepath.Join(dir, f.rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, f.data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// goffiSrc is the Go-side bridge package (rei.dev/std/goffi).
const goffiSrc = `// Package goffi bridges rei's Result and Go's (T, error) for Go callers of rei.
package goffi

import "rei.dev/std/result"

// ToGo folds a rei Result into Go's idiomatic (value, error): Err → (zero, e).
func ToGo[T any](r result.Result[T, error]) (T, error) {
	if e, ok := r.(result.ResultErr[T, error]); ok {
		var zero T
		return zero, e.F0
	}
	return r.(result.ResultOk[T, error]).F0, nil
}

// Ok and Err construct a rei Result from Go, to pass into a rei function.
func Ok[T any](v T) result.Result[T, error]     { return result.ResultOk[T, error]{F0: v} }
func Err[T any](e error) result.Result[T, error] { return result.ResultErr[T, error]{F0: e} }
`

func stdTupleSrc() string {
	var b strings.Builder
	b.WriteString("package tuple\n\n")
	for n := 1; n <= 16; n++ {
		tps := make([]string, n)
		fields := make([]string, n)
		for i := range n {
			tps[i] = fmt.Sprintf("T%d any", i)
			fields[i] = fmt.Sprintf("F%d T%d", i, i)
		}
		fmt.Fprintf(&b, "type Tuple%d[%s] struct { %s }\n", n, strings.Join(tps, ", "), strings.Join(fields, "; "))
	}
	return b.String()
}

// usesStd reports whether any generated Go imports the shared std module (i.e.
// the program uses the prelude), so the runner only wires it in when needed.
//
// It inspects each source's actual import set — parsing the import block with
// go/parser and matching import paths under stdModulePath — rather than a raw
// substring scan (REVIEW.md M6): a substring of `rei.dev/std` in a comment or a
// string literal must not force std materialization, and only a genuine import
// should. The import-only parse is cheap and the generated Go is already known
// to parse (codegen formats it). A parse failure falls back to the conservative
// substring check so a runner never silently drops the prelude.
func usesStd(goSources ...string) bool {
	return slices.ContainsFunc(goSources, sourceImportsStd)
}

// sourceImportsStd reports whether a single generated Go source imports the std
// module (the module path itself or a package under it, e.g. rei.dev/std/option).
func sourceImportsStd(src string) bool {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "gen.go", src, parser.ImportsOnly)
	if err != nil {
		return strings.Contains(src, stdModulePath) // conservative fallback
	}
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if path == stdModulePath || strings.HasPrefix(path, stdModulePath+"/") {
			return true
		}
	}
	return false
}

// newModFile builds a minimal go.mod (module + go directive) for path, formatted
// via modfile so it is always toolchain-valid.
func newModFile(path string) ([]byte, error) {
	mf := &modfile.File{}
	if err := mf.AddModuleStmt(path); err != nil {
		return nil, err
	}
	if err := mf.AddGoStmt(goVersion); err != nil {
		return nil, err
	}
	return mf.Format()
}

// addStdReplace points the shared std module at a freshly materialized copy under
// the scratch dir. AddRequire/AddReplace override any directive the project go.mod
// already carries for rei.dev/std, so the result never contains a duplicate
// `replace rei.dev/std` (which the toolchain rejects — REVIEW.md #17).
func addStdReplace(mf *modfile.File) error {
	if err := mf.AddRequire(stdModulePath, "v0.0.0"); err != nil {
		return err
	}
	return mf.AddReplace(stdModulePath, "", "./.reistd", "")
}
