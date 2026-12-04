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

var languageModules = map[string]string{
	"ir/surface": "rei.dev/surface",
	"ir/types":   "rei.dev/types",
	"ir/core":    "rei.dev/core",
	"ir/iface":   "rei.dev/iface",
}

var modules = map[string]string{
	"ir/surface":  "rei.dev/surface",
	"ir/types":    "rei.dev/types",
	"ir/core":     "rei.dev/core",
	"ir/iface":    "rei.dev/iface",
	"compiler":    "rei.dev/compiler",
	"tooling/cli": "rei.dev/cli",
	"tooling/lsp": "rei.dev/lsp",
}

var graph = map[string][]string{
	"rei.dev/surface": {},
	"rei.dev/types":   {},
	"rei.dev/core":    {"rei.dev/types"},
	"rei.dev/iface":   {"rei.dev/types"},

	"rei.dev/compiler/base/source":   {},
	"rei.dev/compiler/base/diag":     {"rei.dev/compiler/base/source"},
	"rei.dev/compiler/syntax/strlit": {},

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

	"rei.dev/compiler/typing/types": {"rei.dev/types"},
	"rei.dev/compiler/ffi":          {"rei.dev/compiler/syntax/token", "rei.dev/compiler/typing/types"},
	"rei.dev/compiler/typing/typecheck": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/ffi", "rei.dev/compiler/stdlib",
		"rei.dev/compiler/syntax/strlit", "rei.dev/compiler/typing/types",
		"rei.dev/iface", "rei.dev/surface", "rei.dev/types",
	},

	"rei.dev/compiler/typing/elaborate": {
		"rei.dev/compiler/base/diag", "rei.dev/compiler/syntax/strlit",
		"rei.dev/compiler/typing/typecheck", "rei.dev/compiler/typing/types",
		"rei.dev/core", "rei.dev/iface", "rei.dev/surface", "rei.dev/types",
	},

	"rei.dev/compiler/backend/codegen": {"rei.dev/core", "rei.dev/types"},
}

func TestLanguagesAreClosed(t *testing.T) {
	for dir, self := range languageModules {
		for file, imports := range fileImports(t, dir, true) {
			for _, imp := range imports {
				if isStdlib(imp) || imp == self || slices.Contains(graph[self], imp) {
					continue
				}
				t.Errorf("%s imports %s, which %s does not depend on.\nA language names no producer and no consumer; if it needs one, it is not a language.", file, imp, self)
			}
		}
	}
}

func TestLanguageModulesRequireNothingElse(t *testing.T) {
	for dir, self := range languageModules {
		want := graph[self]
		got := requires(t, dir)
		for _, r := range got {
			if !slices.Contains(want, r) {
				t.Errorf("%s/go.mod requires %s; its layer allows %v", dir, r, want)
			}
		}
	}
}

func TestGraph(t *testing.T) {
	for pkg, imports := range packageImports(t) {
		allowed, listed := graph[pkg]
		if !listed {
			continue
		}
		for _, imp := range imports {
			if !slices.Contains(allowed, imp) {
				t.Errorf("%s imports %s, which its layer does not allow.\nIf the edge is intended, say so in docs/compiler/ARCHITECTURE.md §2.1 and add it here.", pkg, imp)
			}
		}
	}
}

func TestBackEndReadsCoreOnly(t *testing.T) {
	for _, imp := range packageImports(t)["rei.dev/compiler/backend/codegen"] {
		if imp != "rei.dev/core" && imp != "rei.dev/types" {
			t.Errorf("backend/codegen imports %s; it must read core and nothing else", imp)
		}
	}
}

func TestSolverNeverSeesATerm(t *testing.T) {
	all := packageImports(t)
	for _, pkg := range []string{"rei.dev/compiler/typing/types", "rei.dev/iface"} {
		if slices.Contains(all[pkg], "rei.dev/core") {
			t.Errorf("%s imports rei.dev/core; it is stated in the type language and must not see a term", pkg)
		}
	}
}

func TestGraphIsComplete(t *testing.T) {
	unlisted := []string{
		"rei.dev/compiler",
		"rei.dev/cli/cmd/rei",
		"rei.dev/lsp/cmd/reilsp",
		"rei.dev/lsp/internal/server",
		"rei.dev/lsp/internal/workspace",
	}
	for pkg := range packageImports(t) {
		if _, ok := graph[pkg]; !ok && !slices.Contains(unlisted, pkg) {
			t.Errorf("package %s is not in the graph; add it (and its edges) here", pkg)
		}
	}
}

func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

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
				out[pkg] = nil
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
			if path != root {
				if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
					return fs.SkipDir
				}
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

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Dir(filepath.Dir(wd))
}
