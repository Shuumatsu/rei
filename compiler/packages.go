package compiler

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/source"
	"rei.dev/compiler/syntax/ast"
)

// packageSources is the parsed contents of one directory treated as a single
// package (MODULES.md §3): every `.rei` file keyed by its stem, with each file's
// source (for diagnostics) and parse bag, plus the stems in deterministic order.
type packageSources struct {
	files map[string]*ast.Module
	srcs  map[string]*source.File
	bags  map[string]*diag.Bag
	order []string // stems, sorted
}

// discoverPackageFiles reads and parses every `.rei` file directly in dir as the
// files of one package (subdirectories are separate packages, not included here).
func discoverPackageFiles(dir string, includeTests bool) (*packageSources, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ps := &packageSources{
		files: map[string]*ast.Module{},
		srcs:  map[string]*source.File{},
		bags:  map[string]*diag.Bag{},
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rei") {
			continue
		}
		if !includeTests && strings.HasSuffix(e.Name(), "_test.rei") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, fname := range names {
		stem := strings.TrimSuffix(fname, ".rei")
		f, mod, bag := load(filepath.Join(dir, fname))
		ps.files[stem] = mod
		ps.srcs[stem] = f
		ps.bags[stem] = bag
		ps.order = append(ps.order, stem)
	}
	return ps, nil
}

// mainStem returns the stem of the file defining `fn main` (the package is an
// entry/command), or "" if none does.
func (ps *packageSources) mainStem() string {
	for _, stem := range ps.order {
		if ps.files[stem] != nil && hasMain(ps.files[stem]) {
			return stem
		}
	}
	return ""
}

// packageImportPaths gathers the cross-package import paths across the package's
// files (a sibling-file name is implicit and skipped — MODULES.md §4, §7).
func packageImportPaths(ps *packageSources) []string {
	seen := map[string]bool{}
	var paths []string
	for _, stem := range ps.order {
		if ps.files[stem] == nil {
			continue
		}
		for _, imp := range ps.files[stem].Imports {
			p, err := strconv.Unquote(imp.Path)
			if err != nil || ps.files[p] != nil { // malformed, or a sibling file
				continue
			}
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths
}
