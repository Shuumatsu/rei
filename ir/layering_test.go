package ir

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

// The contract of doc.go, asserted rather than stated. Both properties this module
// exists to have are absences — nothing here names a phase, and the packages form a
// forest — and an absence is invisible to every other test: adding the import that
// destroys one breaks nothing until someone notices. This file is what notices.

const modulePath = "rei.dev/ir"

// graph is the complete set of in-module imports each package may have.
var graph = map[string][]string{
	"":        {}, // this package: the module's doc, no code
	"span":    {},
	"types":   {},
	"surface": {"span"},
	"core":    {"types"},
	"iface":   {"types"},
}

// TestModuleIsClosed is the property the module boundary was drawn for: a
// representation is a value, so it can be built, held, encoded and compared without a
// producer's mutable state. Closure decides that structurally — with no path out of
// the module there is no phase to reach into, and no way to acquire one later without
// editing go.mod. Test files are held to it too, because a test that reached for the
// checker would make the module unbuildable on its own, which is the thing being kept.
func TestModuleIsClosed(t *testing.T) {
	for file, imports := range fileImports(t, true) {
		for _, imp := range imports {
			if isStdlib(imp) || imp == modulePath || strings.HasPrefix(imp, modulePath+"/") {
				continue
			}
			t.Errorf("%s imports %s, which is outside this module.\nA representation names no producer and no consumer; if this package needs one, it is not a representation.", file, imp)
		}
	}
}

// TestGraph asserts the shape inside the module: surface over span, core and iface
// over types, and no other edge. A representation depends on the language its nodes
// are stated in and on nothing else, which is what keeps each one separately
// meaningful — core does not acquire a surface span, surface does not acquire a
// solved type, and neither names the alphabet a lexer happens to use.
func TestGraph(t *testing.T) {
	for pkg, imports := range packageImports(t) {
		allowed, listed := graph[pkg]
		if !listed {
			continue // reported by TestGraphIsComplete
		}
		for _, imp := range imports {
			if !slices.Contains(allowed, imp) {
				t.Errorf("%s imports %s, which the graph does not allow.\nIf the edge is intended, say so in doc.go and add it here.", pkg, imp)
			}
		}
	}
}

// TestGraphIsComplete keeps the table honest: a new representation must be placed in
// the graph explicitly, not silently exempted by being absent.
func TestGraphIsComplete(t *testing.T) {
	for pkg := range packageImports(t) {
		if _, ok := graph[pkg]; !ok {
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

// packageImports maps each package (module-relative, "" for the root) to its
// in-module imports, from non-test files only.
func packageImports(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for file, imports := range fileImports(t, false) {
		pkg := filepath.ToSlash(filepath.Dir(file))
		if pkg == "." {
			pkg = ""
		}
		if _, seen := out[pkg]; !seen {
			out[pkg] = nil // a package with no in-module imports still exists
		}
		for _, imp := range imports {
			in, ok := strings.CutPrefix(imp, modulePath+"/")
			if ok && !slices.Contains(out[pkg], in) {
				out[pkg] = append(out[pkg], in)
			}
		}
	}
	return out
}

// fileImports maps each Go file (module-relative) to every path it imports.
func fileImports(t *testing.T, includeTests bool) map[string][]string {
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
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(rel)] = append(out[filepath.ToSlash(rel)], p)
		}
		if _, seen := out[filepath.ToSlash(rel)]; !seen {
			out[filepath.ToSlash(rel)] = nil
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}
