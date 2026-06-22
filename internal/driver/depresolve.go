package driver

// External rei-library resolution (M-C). An import that is neither a local
// sibling module nor a Go FFI package may be a rei dependency: a published rei
// library ships a `.d.rei` interface next to its compiled Go. We locate the
// dependency's directory via the project's go.mod (a local `replace`, or the
// module cache for a required version) and load its `.d.rei` so the consumer can
// type-check against it without the library's source.

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"

	"rei/internal/sema"
)

// resolveReiDeps loads the interfaces of any external rei dependencies among the
// given import paths, using the project's go.mod. Paths that don't resolve to a
// `.d.rei` are omitted (sema then treats them as Go FFI packages).
func resolveReiDeps(projDir string, importPaths []string) map[string]*sema.ModuleIface {
	out := map[string]*sema.ModuleIface{}
	data, err := os.ReadFile(filepath.Join(projDir, "go.mod"))
	if err != nil {
		return out // no go.mod → no external rei deps
	}
	mf, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return out
	}
	for _, ip := range importPaths {
		dir := depDir(projDir, mf, ip)
		if dir == "" {
			continue
		}
		base := ip[strings.LastIndexByte(ip, '/')+1:]
		text, err := os.ReadFile(filepath.Join(dir, base+".d.rei"))
		if err != nil {
			continue
		}
		iface, err := sema.LoadDRei(string(text))
		if err != nil {
			continue
		}
		if iface.GoImportPath == "" {
			iface.GoImportPath = ip
		}
		out[ip] = iface
	}
	return out
}

// depDir maps an import path to its on-disk directory via the project's go.mod:
// a local `replace mod => ./dir` (resolved relative to projDir), else the module
// cache entry for a required version.
func depDir(projDir string, mf *modfile.File, importPath string) string {
	for _, r := range mf.Replace {
		if importPath == r.Old.Path || strings.HasPrefix(importPath, r.Old.Path+"/") {
			repl := r.New.Path
			if !modfile.IsDirectoryPath(repl) {
				continue
			}
			if !filepath.IsAbs(repl) {
				repl = filepath.Join(projDir, repl)
			}
			return filepath.Join(repl, subPath(importPath, r.Old.Path))
		}
	}
	cache := moduleCache()
	if cache == "" {
		return ""
	}
	for _, req := range mf.Require {
		if importPath == req.Mod.Path || strings.HasPrefix(importPath, req.Mod.Path+"/") {
			return filepath.Join(cache, req.Mod.Path+"@"+req.Mod.Version, subPath(importPath, req.Mod.Path))
		}
	}
	return ""
}

func subPath(importPath, modPath string) string {
	return strings.TrimPrefix(strings.TrimPrefix(importPath, modPath), "/")
}

func moduleCache() string {
	if c := os.Getenv("GOMODCACHE"); c != "" {
		return c
	}
	if gp := os.Getenv("GOPATH"); gp != "" {
		return filepath.Join(gp, "pkg", "mod")
	}
	return ""
}
