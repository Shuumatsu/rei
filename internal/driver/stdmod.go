package driver

// The shared rei standard-library module. Generated code aliases/imports its
// packages (rei.dev/std/option, …) so the prelude types are a single shared Go
// type across every compiled rei package and library. For `rei run` it is
// materialized into the scratch module and wired in via a local replace; a
// published program would depend on it as an ordinary Go module.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rei/internal/codegen"
	"rei/internal/sema"
	"rei/internal/stdlib"
)

// stdModulePath is the Go module path of the shared rei standard library; it must
// match codegen's stdModulePath so imports/aliases resolve.
const stdModulePath = "rei.dev/std"

// materializeStd writes the shared standard-library module into dir: each stdlib
// module compiled to its own Go package, plus a go.mod.
func materializeStd(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+stdModulePath+"\n\ngo 1.26\n"), 0o644); err != nil {
		return err
	}
	for _, m := range stdlib.Modules() {
		info, _, bag := sema.CheckBootstrap(m.AST, nil)
		if bag.HasErrors() {
			return fmt.Errorf("internal: stdlib module %q failed to type-check", m.Name)
		}
		goSrc, err := codegen.EmitPackage(m.Name+".rei", m.AST, info, m.Name)
		if err != nil {
			return err
		}
		pkgDir := filepath.Join(dir, m.Name)
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(pkgDir, m.Name+".go"), []byte(goSrc), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// usesStd reports whether any generated Go imports the shared std module (i.e.
// the program uses the prelude), so the runner only wires it in when needed.
func usesStd(goSources ...string) bool {
	for _, g := range goSources {
		if strings.Contains(g, stdModulePath) {
			return true
		}
	}
	return false
}

// withStdReplace appends the require/replace that points the shared std module at
// a freshly materialized copy under the scratch dir; returns the augmented go.mod.
func withStdReplace(gomod string) string {
	return gomod + fmt.Sprintf("\nrequire %s v0.0.0\n\nreplace %s => ./.reistd\n", stdModulePath, stdModulePath)
}
