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

// The layering of docs/compiler/ARCHITECTURE.md §2.1, asserted rather than observed.
// Every decoupling in this compiler is an absence — the back end does not read surface
// syntax, nothing downstream of elaboration names the checker — and an absence is
// invisible to every other test in the repo: adding the import that destroys it breaks
// nothing until someone notices. This file is what notices.
//
// The protocol half of the rule is not here. Every representation lives in rei.dev/ir,
// whose own layering_test.go asserts that the module imports nothing outside itself, so
// "a representation names no phase" is a property of a module rather than of a table
// this file has to keep in step.
//
// Only non-test files are checked. A test may import anything (a codegen test builds
// its input with the checker), and that freedom is not what decays.

const (
	modulePrefix = "rei.dev/compiler"
	irPrefix     = "rei.dev/ir"
)

// layering is the complete set of non-stdlib imports each package may have, written
// module-relative: "typing/types" for this module, "ir/core" for a representation. A
// package absent from the table (the root driver) may import anything.
var layering = map[string][]string{
	"base/source":   {},
	"base/diag":     {"base/source", "ir/span"},
	"syntax/strlit": {},

	// token is the lexer's alphabet. Only the packages that lex, parse, or have to
	// ask whether a name is a rei keyword may see it; a tree node names a production
	// of SYNTAX.md §8 instead, so no later phase re-derives an operator from a token.
	"syntax/token":  {"ir/span"},
	"syntax/lexer":  {"base/diag", "syntax/strlit", "syntax/token", "ir/span"},
	"syntax/parser": {"base/diag", "syntax/lexer", "syntax/token", "ir/span", "ir/surface"},
	"stdlib":        {"syntax/parser", "ir/surface"},

	// The checker's own type language may export itself into the IRs' (types.Solved),
	// which is the one-way door at the elaboration boundary.
	"typing/types": {"ir/types"},
	"ffi":          {"typing/types", "syntax/token"},
	"typing/typecheck": {
		"base/diag", "ffi", "stdlib", "syntax/strlit", "typing/types",
		"ir/iface", "ir/span", "ir/surface", "ir/types",
	},

	// Elaboration is the one pass that spans two representations: it reads the surface
	// IR and emits core, fused with checking because it is type-directed
	// (ELABORATION.md §1, ARCHITECTURE.md §4). It is the only package that may name the
	// checker.
	"typing/elaborate": {
		"base/diag", "syntax/strlit", "typing/typecheck", "typing/types",
		"ir/core", "ir/iface", "ir/surface", "ir/types",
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
				t.Errorf("%s imports %s, which its layer does not allow.\nIf the edge is intended, say so in docs/compiler/ARCHITECTURE.md §2.1 and add it here.", pkg, imp)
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

// packageImports maps each package (module-relative) to its non-stdlib imports, with
// a representation written "ir/…".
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
			in, ok := strings.CutPrefix(p, modulePrefix+"/")
			if !ok {
				if in, ok = strings.CutPrefix(p, irPrefix+"/"); ok {
					in = "ir/" + in
				}
			}
			if ok && !slices.Contains(out[pkg], in) {
				out[pkg] = append(out[pkg], in)
			}
		}
		if _, seen := out[pkg]; !seen {
			out[pkg] = nil // a package with no such imports still exists
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}
