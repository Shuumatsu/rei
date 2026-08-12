package compiler

// External rei-library resolution (M-C). An import that is neither a local
// sibling module nor a Go FFI package may be a rei dependency: a published rei
// library ships a `.d.rei` interface next to its compiled Go. We locate the
// dependency's directory via the project's go.mod (a local `replace`, or the
// module cache for a required version) and load its `.d.rei` so the consumer can
// type-check against it without the library's source.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"

	"rei.dev/compiler/typing/typecheck"
)

// depError is a dependency-resolution error that remembers the import path it
// concerns, so the project builder can anchor it at the offending import node's
// position in the importing module (REVIEW.md L10) instead of a placeholder.
type depError struct {
	path string
	err  error
}

func (e depError) Error() string { return e.err.Error() }
func (e depError) Unwrap() error { return e.err }

// resolveReiDeps loads the interfaces of any external rei dependencies among the
// given import paths, using the project's go.mod. A path with no `.d.rei` is
// omitted (typecheck then treats it as a Go FFI package); a path whose `.d.rei` exists
// but fails to parse is reported as an error rather than silently degraded — a
// malformed dependency interface otherwise surfaces as confusing, far-removed
// type errors at the use site.
func resolveReiDeps(projDir string, importPaths []string) (map[string]*typecheck.ModuleIface, []error) {
	out := map[string]*typecheck.ModuleIface{}
	data, err := os.ReadFile(filepath.Join(projDir, "go.mod"))
	if err != nil {
		return out, nil // no go.mod → no external rei deps
	}
	mf, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return out, nil
	}
	var errs []error
	// Work through the dependency paths, enqueuing each loaded interface's own rei
	// dependencies, so the result is the transitive closure: a consumer can inspect
	// a type that a direct dependency's API exposes from a module further down the
	// chain (matching Go/Rust's transitive type visibility).
	queue := append([]string(nil), importPaths...)
	seen := map[string]bool{}
	for len(queue) > 0 {
		ip := queue[0]
		queue = queue[1:]
		if seen[ip] {
			continue
		}
		seen[ip] = true
		dir := depDir(projDir, mf, ip)
		if dir == "" {
			continue
		}
		base := ip[strings.LastIndexByte(ip, '/')+1:]
		text, err := os.ReadFile(filepath.Join(dir, base+".d.rei"))
		if err != nil {
			continue // no interface file → not a (resolvable) rei dependency
		}
		iface, err := typecheck.LoadDRei(string(text))
		if err != nil {
			// Only a file that self-identifies as a rei interface (opens with a
			// `(module …)` form) is a malformed dependency worth failing on; a Go FFI
			// package that merely ships a coincidental <base>.d.rei is not — degrade
			// to FFI silently, as before.
			if looksLikeDRei(text) {
				errs = append(errs, depError{path: ip, err: fmt.Errorf("rei dependency %q: invalid interface %s.d.rei: %w", ip, base, err)})
			}
			continue
		}
		if iface.GoImportPath == "" {
			iface.GoImportPath = ip
		}
		out[ip] = iface
		queue = append(queue, iface.Deps...) // follow this module's own rei dependencies
	}
	return out, errs
}

// looksLikeDRei reports whether text is plausibly a rei interface artifact: its
// first non-comment, non-blank content opens a `(module …)` form. Used to tell a
// malformed rei interface (worth a diagnostic) from an unrelated file that merely
// shares the <base>.d.rei name in a Go FFI package.
func looksLikeDRei(text []byte) bool {
	s := strings.TrimSpace(string(text))
	for strings.HasPrefix(s, ";") { // skip leading S-expr line comments
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return false
		}
		s = strings.TrimSpace(s[i+1:])
	}
	return strings.HasPrefix(s, "(module")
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
