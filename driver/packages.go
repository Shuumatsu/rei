package driver

import (
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"rei.dev/sema"
	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/syntax/ast"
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

// combinePackage concatenates the package's files into one ast.Module (decls in
// stem order) so codegen emits a single Go package. Codegen reads only Decls; the
// import set is reconstructed from the merged Info.
func combinePackage(ps *packageSources) *ast.Module {
	m := &ast.Module{}
	for _, stem := range ps.order {
		f := ps.files[stem]
		if f == nil {
			continue
		}
		m.Imports = append(m.Imports, f.Imports...)
		m.Decls = append(m.Decls, f.Decls...)
	}
	return m
}

// mergeInfos folds the per-file sema.Info of a package into one. The node-keyed
// maps never overlap (each file owns its nodes); the string-keyed maps (imported
// modules, FFI, foreign types) merge idempotently. The first file's Info is reused
// as the accumulator (it already has every map allocated).
func mergeInfos(order []string, infos map[string]*sema.Info) *sema.Info {
	var out *sema.Info
	for _, stem := range order {
		in := infos[stem]
		if in == nil {
			continue
		}
		if out == nil {
			out = in
			continue
		}
		maps.Copy(out.Types, in.Types)
		maps.Copy(out.FnScheme, in.FnScheme)
		maps.Copy(out.Records, in.Records)
		maps.Copy(out.Cons, in.Cons)
		maps.Copy(out.Pipes, in.Pipes)
		maps.Copy(out.Uses, in.Uses)
		maps.Copy(out.FFI, in.FFI)
		maps.Copy(out.ForeignTypes, in.ForeignTypes)
		maps.Copy(out.ReiModules, in.ReiModules)
		maps.Copy(out.ReiTypeModules, in.ReiTypeModules)
		maps.Copy(out.TypeParamBounds, in.TypeParamBounds)
		maps.Copy(out.Idents, in.Idents)
		maps.Copy(out.CallTypeArgs, in.CallTypeArgs)
	}
	return out
}
