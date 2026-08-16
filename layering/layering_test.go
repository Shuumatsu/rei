package layering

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

// Every decoupling in this repository is an absence — a language does not name a
// phase, the back end does not read surface syntax, the solver never sees a core
// term — and an absence is invisible to every other test: adding the import that
// destroys it breaks nothing until someone notices. This file is what notices.
//
// Only non-test files are checked. A test may import anything (a codegen test builds
// its input with the checker), and that freedom is not what decays. The one exception
// is a language module, held to its closure in its tests too, because a test that
// reached for a phase would make the module unbuildable on its own.

// languages are the modules that define a rei program rather than process one. Each
// is closed: nothing in it, tests included, names anything outside it.
var languages = []string{"surface", "types", "core", "iface"}

// graph is the complete set of non-stdlib imports each package may have, keyed by
// import path. A package absent from the table (a driver, a main) may import anything
// already allowed to its module.
var graph = map[string][]string{
	// The languages. surface and types are leaves; core and iface are stated over the
	// type language and over nothing else.
	"rei.dev/surface": {},
	"rei.dev/types":   {},
	"rei.dev/core":    {"rei.dev/types"},
	"rei.dev/iface":   {"rei.dev/types"},

	// The compiler's own vocabulary. source is the only place a byte offset becomes a
	// line and column, so nothing else carries one.
	"rei.dev/compiler/base/source":   {},
	"rei.dev/compiler/base/diag":     {"rei.dev/compiler/base/source"},
	"rei.dev/compiler/syntax/strlit": {},

	// token is the lexer's alphabet. It reaches no further than parsing, ffi (which
	// asks whether a Go name is a rei keyword) and the language server (which re-lexes
	// for semantic tokens); a tree node names a production of SYNTAX.md §8 instead.
	"rei.dev/compiler/syntax/token": {},
	"rei.dev/compiler/syntax/lexer": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/syntax/strlit",
		"rei.dev/compiler/syntax/token",
	},
	"rei.dev/compiler/syntax/parser": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/syntax/lexer",
		"rei.dev/compiler/syntax/token", "rei.dev/surface",
	},
	"rei.dev/compiler/stdlib": {"rei.dev/compiler/syntax/parser", "rei.dev/surface"},

	// The checker's own type language may export itself into the languages' (Solved),
	// which is the one-way door at the elaboration boundary. It is a solver: Meta,
	// unification and substitution live here, and it has no business seeing a term.
	"rei.dev/compiler/typing/types": {"rei.dev/types"},
	"rei.dev/compiler/ffi":          {"rei.dev/compiler/syntax/token", "rei.dev/compiler/typing/types"},
	"rei.dev/compiler/typing/typecheck": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/ffi", "rei.dev/compiler/stdlib",
		"rei.dev/compiler/syntax/strlit", "rei.dev/compiler/typing/types",
		"rei.dev/iface", "rei.dev/surface", "rei.dev/types",
	},

	// Elaboration is the one pass that spans two languages: it reads surface and emits
	// core, fused with checking because it is type-directed (ELABORATION.md §1). It is
	// the only package that may name the checker.
	"rei.dev/compiler/typing/elaborate": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/syntax/strlit",
		"rei.dev/compiler/typing/typecheck", "rei.dev/compiler/typing/types",
		"rei.dev/core", "rei.dev/iface", "rei.dev/surface", "rei.dev/types",
	},

	// The back end reads core and nothing else.
	"rei.dev/compiler/backend/codegen": {"rei.dev/core", "rei.dev/types"},
}

// TestLanguagesAreClosed is the property the module boundaries were drawn for. A
// language is a value: it can be built, held, encoded and compared without a
// producer's mutable state. Closure decides that structurally — with no path out of
// the module there is no phase to reach into, and no way to acquire one later without
// editing go.mod.
func TestLanguagesAreClosed(t *testing.T) {
	for _, lang := range languages {
		self := "rei.dev/" + lang
		for file, imports := range fileImports(t, lang, true) {
			for _, imp := range imports {
				if isStdlib(imp) || imp == self || slices.Contains(graph[self], imp) {
					continue
				}
				t.Errorf("%s imports %s, which %s does not depend on.\nA language names no producer and no consumer; if it needs one, it is not a language.", file, imp, self)
			}
		}
	}
}

// TestLanguageModulesRequireNothingElse is the same property one level up. A require
// line is how a dependency becomes possible at all outside the workspace, so an
// unexpected one is someone reaching, even before an import appears.
func TestLanguageModulesRequireNothingElse(t *testing.T) {
	for _, lang := range languages {
		want := graph["rei.dev/"+lang]
		got := requires(t, lang)
		for _, r := range got {
			if !slices.Contains(want, r) {
				t.Errorf("%s/go.mod requires %s; its layer allows %v", lang, r, want)
			}
		}
	}
}

// TestGraph asserts no package imports outside its allowance.
func TestGraph(t *testing.T) {
	for pkg, imports := range packageImports(t) {
		allowed, listed := graph[pkg]
		if !listed {
			continue // a driver or a main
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
// of a gap in the language, not a convenience.
func TestBackEndReadsCoreOnly(t *testing.T) {
	for _, imp := range packageImports(t)["rei.dev/compiler/backend/codegen"] {
		if imp != "rei.dev/core" && imp != "rei.dev/types" {
			t.Errorf("backend/codegen imports %s; it must read core and nothing else", imp)
		}
	}
}

// TestSolverNeverSeesATerm is why the type language is its own module rather than
// part of core. typing/types is unification and substitution; iface is a published
// signature. Both are stated in types and neither has a use for a core term, so
// neither may see one — an edge to rei.dev/core here would be a solver that can
// pattern-match an expression.
func TestSolverNeverSeesATerm(t *testing.T) {
	all := packageImports(t)
	for _, pkg := range []string{"rei.dev/compiler/typing/types", "rei.dev/iface"} {
		if slices.Contains(all[pkg], "rei.dev/core") {
			t.Errorf("%s imports rei.dev/core; it is stated in the type language and must not see a term", pkg)
		}
	}
}

// TestGraphIsComplete keeps the table honest: a new package must be placed in the
// graph explicitly, not silently exempted by being absent. The drivers and mains are
// listed here so that adding one is also a deliberate act.
func TestGraphIsComplete(t *testing.T) {
	unlisted := []string{"rei.dev/compiler", "rei.dev/cli/cmd/rei", "rei.dev/lsp/cmd/reilsp",
		"rei.dev/lsp/internal/server", "rei.dev/lsp/internal/workspace"}
	for pkg := range packageImports(t) {
		if _, ok := graph[pkg]; !ok && !slices.Contains(unlisted, pkg) {
			t.Errorf("package %s is not in the graph; add it (and its edges) here", pkg)
		}
	}
}

// isStdlib reports whether an import path names a standard-library package. Every
// module path's first element is a domain and so carries a dot; no standard-library
// path does.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// modules are the workspace's module directories, each relative to the repository
// root, paired with the module path it declares.
var modules = map[string]string{
	"surface": "rei.dev/surface", "types": "rei.dev/types",
	"core": "rei.dev/core", "iface": "rei.dev/iface",
	"compiler": "rei.dev/compiler", "cli": "rei.dev/cli", "lsp": "rei.dev/lsp",
}

// packageImports maps each package's import path to its non-stdlib imports, from
// non-test files across every module.
func packageImports(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for dir, path := range modules {
		for file, imports := range fileImports(t, dir, false) {
			pkg := path
			if rel := filepath.ToSlash(filepath.Dir(strings.TrimPrefix(file, dir+"/"))); rel != "." {
				pkg = path + "/" + rel
			}
			if _, seen := out[pkg]; !seen {
				out[pkg] = nil // a package with no such imports still exists
			}
			for _, imp := range imports {
				if !isStdlib(imp) && strings.HasPrefix(imp, "rei.dev/") && !slices.Contains(out[pkg], imp) {
					out[pkg] = append(out[pkg], imp)
				}
			}
		}
	}
	return out
}

// requires returns the rei.dev module paths a module's go.mod requires.
func requires(t *testing.T, dir string) []string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(repoRoot(t), dir, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var out []string
	for _, line := range strings.Split(string(text), "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) >= 1 && f[0] == "require" {
			f = f[1:]
		}
		if len(f) >= 1 && strings.HasPrefix(f[0], "rei.dev/") {
			out = append(out, f[0])
		}
	}
	return out
}

// fileImports maps each Go file under a module directory (repository-relative) to
// every path it imports.
func fileImports(t *testing.T, dir string, includeTests bool) map[string][]string {
	t.Helper()
	root := filepath.Join(repoRoot(t), dir)
	out := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !includeTests && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot(t), path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		out[key] = nil
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			out[key] = append(out[key], p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return out
}

// repoRoot is the directory holding go.work, which is this module's parent.
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Dir(wd)
}
