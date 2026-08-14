package compiler

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The layering of docs/compiler/IR.md §6, asserted rather than observed. Every
// decoupling in this compiler is an absence — core does not reach into the checker,
// the back end does not read surface syntax — and an absence is invisible to every
// other test in the repo: adding the import that destroys it breaks nothing until
// someone notices. This file is what notices.
//
// Only non-test files are checked. A test may import anything (a codegen test builds
// its input with the checker), and that freedom is not what decays.

const modulePrefix = "rei.dev/compiler"

// protocol packages are representations: a type language, an IR, a published
// interface, the surface tree. They are values, not machinery, and the rule that keeps
// them so is that they import no phase package.
var protocol = []string{
	"base/diag", "base/source", "base/token",
	"ir/core", "ir/iface", "ir/types",
	"syntax/ast", "syntax/strlit",
}

// layering is the complete set of in-module imports each package may have. A package
// absent from the table (the root driver) may import anything.
var layering = map[string][]string{
	"base/token":    {},
	"base/source":   {},
	"base/diag":     {"base/source", "base/token"},
	"syntax/strlit": {},
	"syntax/ast":    {"base/token"},

	// The IRs. Each depends on the solved type language and nothing else, which is what
	// makes an IR node a finished value (CORE_IR.md §2.2.1).
	"ir/types": {},
	"ir/core":  {"ir/types"},
	"ir/iface": {"ir/types"},

	"syntax/lexer":  {"base/diag", "base/token", "syntax/strlit"},
	"syntax/parser": {"base/diag", "base/token", "syntax/ast", "syntax/lexer"},
	"stdlib":        {"syntax/ast", "syntax/parser"},

	// The checker's own type language may export itself into the IRs' (types.Solved),
	// which is the one-way door at the elaboration boundary.
	"typing/types": {"ir/types"},
	"ffi":          {"base/token", "typing/types"},
	"typing/typecheck": {
		"base/diag", "base/token", "ffi", "ir/iface", "ir/types",
		"stdlib", "syntax/ast", "syntax/strlit", "typing/types",
	},

	// Elaboration is the one pass that spans two representations: it reads the surface
	// IR and emits core, fused with checking because it is type-directed
	// (ELABORATION.md §1, IR.md §3). It is the only package that may name the checker.
	"ir/elaborate": {
		"base/diag", "base/token", "ir/core", "ir/iface", "ir/types",
		"syntax/ast", "syntax/strlit", "typing/typecheck", "typing/types",
	},

	// The back end reads core and nothing else.
	"backend/codegen": {"ir/core", "ir/types"},
}

// TestLayering asserts no package imports outside its allowance.
func TestLayering(t *testing.T) {
	for pkg, imports := range packageImports(t) {
		allowed, listed := layering[pkg]
		if !listed {
			continue // the driver
		}
		for _, imp := range imports {
			if !slices.Contains(allowed, imp) {
				t.Errorf("%s imports %s, which its layer does not allow.\nIf the edge is intended, say so in docs/compiler/IR.md §6 and add it here.", pkg, imp)
			}
		}
	}
}

// TestProtocolPackagesImportNoPhase is the rule the table exists to serve. A protocol
// package that reaches into a phase stops being a value: it acquires that phase's
// mutable state, its identity semantics, and its build order. Relaxing this means
// reclassifying a package, which is a deliberate act rather than one more import line.
func TestProtocolPackagesImportNoPhase(t *testing.T) {
	all := packageImports(t)
	for _, pkg := range protocol {
		for _, imp := range all[pkg] {
			if !slices.Contains(protocol, imp) {
				t.Errorf("protocol package %s imports phase package %s", pkg, imp)
			}
		}
	}
}

// TestBackEndReadsCoreOnly names the property IR.md §2.1 keeps: translate is a fold
// over core, so the back end has no reason to see surface syntax, the checker, or its
// solver. Every earlier violation of this was a fact core failed to carry — a literal
// left as a lexeme, a type argument left unsolved — so an import here is the symptom
// of a gap in the IR, not a convenience.
func TestBackEndReadsCoreOnly(t *testing.T) {
	for _, imp := range packageImports(t)["backend/codegen"] {
		if imp != "ir/core" && imp != "ir/types" {
			t.Errorf("backend/codegen imports %s; it must read core and nothing else", imp)
		}
	}
}

// packageImports maps each package (module-relative) to its in-module imports.
func packageImports(t *testing.T) map[string][]string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	out := map[string][]string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		if pkg == "." {
			pkg = ""
		}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if in, ok := strings.CutPrefix(p, modulePrefix+"/"); ok && !slices.Contains(out[pkg], in) {
				out[pkg] = append(out[pkg], in)
			}
		}
		if _, seen := out[pkg]; !seen {
			out[pkg] = nil // a package with no in-module imports still exists
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

// TestLayeringTableIsComplete keeps the table honest: a new package must be placed in
// the layering explicitly, not silently exempted by being absent.
func TestLayeringTableIsComplete(t *testing.T) {
	for pkg := range packageImports(t) {
		if pkg == "" {
			continue // the driver
		}
		if _, ok := layering[pkg]; !ok {
			t.Errorf("package %s is not in the layering table; add it (and its layer) here", pkg)
		}
	}
}
