package compiler

// Project (multi-module) builds. A project is a directory of `.rei` files; each
// file is a module compiled to its own Go package, and the module that defines
// `fn main` becomes Go `package main`. A rei `import "mod"` naming a sibling
// module surfaces that module's `pub` functions for cross-module calls. This is
// the M-A core of the module system (rei module → Go package); a single rei file
// remains a one-module project handled by Build/Run.

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"rei.dev/core"
	"rei.dev/iface"

	"golang.org/x/mod/modfile"

	"rei.dev/compiler/backend/codegen"
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/source"
	"rei.dev/compiler/typing/elaborate"
	"rei.dev/compiler/typing/typecheck"
	"rei.dev/surface"
)

// projModulePath is the default Go module path for a project with no go.mod;
// submodules import each other as projModulePath + "/" + name.
const projModulePath = "reimain"

// projectModulePath is the project's module path: its go.mod module directive,
// or the default. This is the base import path under which the project's modules
// are published, so a `.d.rei` records the real path a consumer will import.
func projectModulePath(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if p := modfile.ModulePath(data); p != "" {
			return p
		}
	}
	return projModulePath
}

// ProjectResult is the outcome of building a project: one ModuleBuild per module
// plus project-level diagnostics (discovery, duplicate names, import cycles).
type ProjectResult struct {
	Dir     string
	Modules []*ModuleBuild
	Bag     *diag.Bag
	// file is a placeholder source used only for anchored project diagnostics that
	// were reported into Bag with no real source file. Most project errors now carry
	// a real file+position (anchoredErrs) or are plain process-level lines
	// (globalErrs) — see REVIEW.md L10.
	file *source.File
	// anchoredErrs are project-level diagnostics that DO have a real source
	// position (a duplicate module's own file, an import node, …); each is rendered
	// against its own file so the output points at real code, not a fake :0:0:.
	anchoredErrs []anchoredDiag
	// globalErrs are project-wide conditions with no meaningful source location
	// (no `main`, no `.rei` files, workspace load failure). They render as plain
	// `rei: <message>` lines rather than a misleading file:0:0: anchor.
	globalErrs  []string
	ifaces      map[string]*iface.Module // full Go import path -> checked interface
	depProjects []*ProjectResult         // source projects compiled from the active go.work
	// entryModule is the name of the module defining `fn main`, resolved once during
	// the build (assignBindings) instead of re-scanned at run time (REVIEW.md L12).
	// Empty when the project has no entry (a library, or an error build).
	entryModule string
}

// anchoredDiag is a project-level diagnostic carrying its own source file, so it
// renders with a real caret instead of the placeholder :0:0:.
type anchoredDiag struct {
	file *source.File
	bag  *diag.Bag
}

// globalErrf records a project-wide error with no source location: it renders as a
// plain `rei: <message>` line, never a fake file:0:0: anchor (REVIEW.md L10).
func (pr *ProjectResult) globalErrf(format string, args ...any) {
	pr.globalErrs = append(pr.globalErrs, fmt.Sprintf(format, args...))
}

// ModuleBuild is one module's compile result.
type ModuleBuild struct {
	Name   string
	GoPath string // output path relative to the project root, e.g. "main.go" or "mathx/mathx.go"
	File   *source.File
	Bag    *diag.Bag
	Core   *core.Module
	Go     string // generated Go (empty if a stage before codegen failed)
	DRei   string // serialized .d.rei interface (M-C), for publishing the module
	IsMain bool
}

// IsDir reports whether path is a directory (a project), as opposed to a file.
func IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// BuildProject discovers, type-checks, and code-generates every module in dir.
func BuildProject(dir string) *ProjectResult {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	ctx, err := newProjectBuildContext(abs)
	if err != nil {
		pr := &ProjectResult{Dir: abs, Bag: &diag.Bag{}, file: source.New(abs, ""), ifaces: map[string]*iface.Module{}}
		pr.globalErrf("cannot load Go workspace: %v", err)
		return pr
	}
	pr := buildProject(ctx, abs)
	ctx.finishTop(abs, pr)
	return pr
}

// BuildProjectTests is BuildProject in test mode: it includes sibling
// *_test.rei modules for the target project only. Workspace dependencies are
// still built as production libraries.
func BuildProjectTests(dir string) *ProjectResult {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	ctx, err := newProjectBuildContext(abs)
	if err != nil {
		pr := &ProjectResult{Dir: abs, Bag: &diag.Bag{}, file: source.New(abs, ""), ifaces: map[string]*iface.Module{}}
		pr.globalErrf("cannot load Go workspace: %v", err)
		return pr
	}
	pr := buildProjectMode(ctx, abs, true)
	ctx.finishTop(abs, pr)
	return pr
}

func buildProject(ctx *projectBuildContext, dir string) *ProjectResult {
	return buildProjectMode(ctx, dir, false)
}

func buildProjectMode(ctx *projectBuildContext, dir string, includeTests bool) *ProjectResult {
	if pr := ctx.built[dir]; pr != nil {
		return pr
	}
	if !ctx.enter(dir) {
		return &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*iface.Module{}}
	}
	pr := &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*iface.Module{}}
	defer ctx.leave(dir, pr)

	ps, err := discoverPackageFiles(dir, includeTests)
	if err != nil {
		pr.globalErrf("%v", err)
		return pr
	}
	if len(ps.order) == 0 {
		pr.globalErrf("no .rei files found in %s", dir)
		return pr
	}

	// Cross-package dependencies: imports naming another rei package (a sibling
	// file in the same directory is implicit, MODULES.md §4, §7).
	importPaths := packageImportPaths(ps)
	reiExtern := map[string]*iface.Module{}

	// In-module packages (a subdirectory of this package's own module) are built
	// from source through the build context, with cycle detection; everything else
	// is an external dependency resolved via the project go.mod / workspace.
	external := importPaths
	if rootDir, modPath, ok := moduleRoot(dir); ok {
		external = external[:0]
		for _, ip := range importPaths {
			if ip != modPath && !strings.HasPrefix(ip, modPath+"/") {
				external = append(external, ip)
				continue
			}
			sub := rootDir
			if ip != modPath {
				sub = filepath.Join(rootDir, filepath.FromSlash(strings.TrimPrefix(ip, modPath+"/")))
			}
			if sub == dir {
				continue // self-import; siblings are already implicit
			}
			if !dirHasRei(sub) {
				external = append(external, ip) // a Go package within this module → resolve as FFI
				continue
			}
			dep := buildProjectMode(ctx, sub, false)
			if ProjectHasErrors(dep) {
				pr.Bag.Errorf(0, "in-module dependency %q failed to build", ip)
				continue
			}
			maps.Copy(reiExtern, dep.ifaces) // direct + transitive interfaces
		}
	}

	depExtern, depErrs := resolveReiDeps(dir, external)
	for _, e := range depErrs {
		pr.Bag.Errorf(0, "%v", e)
	}
	maps.Copy(reiExtern, depExtern)
	reiSource, sourceErrs := ctx.sourceInterfaces(dir, external)
	for _, e := range sourceErrs {
		pr.Bag.Errorf(0, "%v", e)
	}
	maps.Copy(reiExtern, reiSource)
	maps.Copy(pr.ifaces, reiExtern)

	// Render each file's parse diagnostics against its own source (a real caret).
	hasErr := false
	for _, stem := range ps.order {
		b := ps.bags[stem]
		if b.HasErrors() {
			hasErr = true
		}
		if b.Count() > 0 {
			pr.anchoredErrs = append(pr.anchoredErrs, anchoredDiag{file: ps.srcs[stem], bag: b})
		}
	}

	// The directory is ONE package: per-file namespaces, each file's `pub` surface
	// visible to siblings as `stem::item` (MODULES.md §3–§4); the whole directory
	// emits a single Go package, named `main` when a file defines `fn main`.
	mainStem := ps.mainStem()
	isMain := mainStem != ""
	goImport := packageImportPath(dir)
	pkgName := goPackageName(lastSeg(goImport)) // the Go selector consumers import this package by
	outPath := filepath.Join(pkgName, pkgName+".go")
	repFile := ps.srcs[ps.order[0]]
	if isMain {
		pkgName, outPath, repFile = "main", "main.go", ps.srcs[mainStem]
		pr.entryModule = "main"
	}

	cfg := typecheck.LoadConfig{Dir: dir, Loader: ctx.loader}
	cm, pkgIface, lerr, sbags := elaborate.ElaboratePackageFiles(ps.files, reiExtern, cfg)
	for _, stem := range ps.order {
		fb := sbags[stem]
		if fb == nil {
			continue
		}
		if fb.HasErrors() {
			hasErr = true
		}
		if fb.Count() > 0 {
			pr.anchoredErrs = append(pr.anchoredErrs, anchoredDiag{file: ps.srcs[stem], bag: fb})
		}
	}
	pkgIface.GoImportPath, pkgIface.GoPkgName, pkgIface.SamePackage = goImport, pkgName, false
	pr.ifaces[goImport] = pkgIface

	mb := &ModuleBuild{Name: pkgName, GoPath: outPath, File: repFile, Bag: &diag.Bag{}, Core: cm, IsMain: isMain}
	if !hasErr {
		if lerr != nil {
			mb.Bag.Errorf(0, "%v", lerr)
		} else if lintErrs := core.Lint(cm, buildCoreLintEnv(cm)); len(lintErrs) > 0 {
			for _, e := range lintErrs {
				mb.Bag.Errorf(0, "internal core lint: %v", e)
			}
		} else if goSrc, cerr := codegen.Translate(cm, pkgName); cerr != nil {
			mb.Bag.Errorf(0, "%v", cerr)
		} else {
			mb.Go = goSrc
		}
		mb.DRei = iface.Emit(pkgIface)
	}
	pr.Modules = append(pr.Modules, mb)
	return pr
}

// packageImportPath is the Go import path of the package at dir: the module path
// of the nearest enclosing go.mod, joined with dir's path relative to that go.mod's
// directory (MODULES.md §3). A directory at the module root keeps the bare module
// path; a subdirectory appends its relative path. With no enclosing go.mod it falls
// back to the default project module path.
func packageImportPath(dir string) string {
	d := dir
	for {
		if data, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			if mp := modfile.ModulePath(data); mp != "" {
				rel, err := filepath.Rel(d, dir)
				if err != nil || rel == "." {
					return mp
				}
				return mp + "/" + filepath.ToSlash(rel)
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return projModulePath
		}
		d = parent
	}
}

// moduleRoot walks up from dir to the nearest enclosing go.mod, returning that
// directory and its module path. ok is false when no go.mod encloses dir.
func moduleRoot(dir string) (root, modulePath string, ok bool) {
	d := dir
	for {
		if data, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			if mp := modfile.ModulePath(data); mp != "" {
				return d, mp, true
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", "", false
		}
		d = parent
	}
}

// lastSeg returns the final `/`-separated element of an import path (the Go
// package selector), e.g. "example.com/foo/geom" -> "geom", "reimain" -> "reimain".
func lastSeg(importPath string) string {
	if i := strings.LastIndexByte(importPath, '/'); i >= 0 {
		return importPath[i+1:]
	}
	return importPath
}

// goPackageName turns an import-path segment into a valid Go package identifier:
// it keeps letters/digits/underscores, maps anything else to '_', and prefixes a
// leading digit (or an empty result) so a name like "001" or "my-pkg" yields a
// legal `package` clause.
func goPackageName(seg string) string {
	var b strings.Builder
	for _, r := range seg {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := b.String()
	switch {
	case s == "":
		return "pkg"
	case s[0] >= '0' && s[0] <= '9':
		return "p" + s
	default:
		return s
	}
}

func hasMain(m *surface.Module) bool {
	for _, d := range m.Decls {
		if fn, ok := d.(*surface.FnDecl); ok && fn.Name == "main" {
			return true
		}
	}
	return false
}

// RunProject builds a project and runs its entry module with the Go toolchain.
// ctx is honored so an interrupt cancels the build/exec of the child (REVIEW.md
// M3); the build and exec phases are split via buildThenRun so a generated-Go
// compile failure is reported with InternalCompileExitCode, distinct from the
// program's own exit code (REVIEW.md M4).
func RunProject(ctx context.Context, dir string, progArgs ...string) (int, *ProjectResult, error) {
	return runProjectMode(ctx, dir, false, progArgs)
}

func RunProjectTests(ctx context.Context, dir string, progArgs ...string) (int, *ProjectResult, error) {
	return runProjectMode(ctx, dir, true, progArgs)
}

func BuildProjectBinary(ctx context.Context, dir, outPath string) (int, *ProjectResult, error) {
	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		return 1, pr, nil
	}
	if pr.entryModule == "" {
		pr.globalErrf("no `main` function found in project %s", dir)
		return 1, pr, nil
	}
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return 1, pr, err
	}
	sc, err := newScratch("rei-build-*")
	if err != nil {
		return 1, pr, err
	}
	defer sc.Cleanup()
	tmp := sc.Dir
	if len(pr.depProjects) > 0 {
		return buildWorkspaceBinary(ctx, tmp, pr, absOut)
	}
	buildDir, err := materializeSingleProjectScratch(tmp, pr)
	if err != nil {
		return 1, pr, err
	}
	code, err := buildBinaryOnly(ctx, buildDir, absOut, nil)
	return code, pr, err
}

func runProjectMode(ctx context.Context, dir string, includeTests bool, progArgs []string) (int, *ProjectResult, error) {
	var pr *ProjectResult
	if includeTests {
		pr = BuildProjectTests(dir)
	} else {
		pr = BuildProject(dir)
	}
	if ProjectHasErrors(pr) {
		return 1, pr, nil
	}
	if pr.entryModule == "" {
		pr.globalErrf("no `main` function found in project %s", dir)
		return 1, pr, nil
	}

	sc, err := newScratch("rei-run-*")
	if err != nil {
		return 1, pr, err
	}
	defer sc.Cleanup()
	tmp := sc.Dir
	execCwd, _ := os.Getwd()

	if len(pr.depProjects) > 0 {
		return runWorkspaceBuild(ctx, tmp, pr, execCwd, progArgs)
	}

	buildDir, err := materializeSingleProjectScratch(tmp, pr)
	if err != nil {
		return 1, pr, err
	}

	code, err := buildThenRunArgs(ctx, tmp, buildDir, execCwd, nil, progArgs)
	return code, pr, err
}

func materializeSingleProjectScratch(tmp string, pr *ProjectResult) (string, error) {
	buildDir := tmp
	if modRoot, _, ok := moduleRoot(pr.Dir); ok {
		if err := copyModuleGoPackages(modRoot, tmp); err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(modRoot, pr.Dir); err == nil && rel != "." {
			buildDir = filepath.Join(tmp, rel)
		}
	}
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return "", err
	}
	srcs := make([]string, 0, len(pr.Modules))
	for _, m := range pr.Modules {
		dst := filepath.Join(buildDir, filepath.Base(m.GoPath))
		if buildDir == tmp {
			dst = filepath.Join(tmp, m.GoPath)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, []byte(m.Go), 0o644); err != nil {
			return "", err
		}
		srcs = append(srcs, m.Go)
	}
	mf, err := scratchModFile(pr.Dir)
	if err != nil {
		return "", err
	}
	if err := writeScratchMod(tmp, mf, srcs...); err != nil {
		return "", err
	}
	return buildDir, nil
}

// scratchModFile builds the *modfile.File for the run scratch module: the
// project's module path and go directive, plus its require/replace directives (so
// external rei dependencies resolve), with relative replace targets rewritten to
// absolute paths since the scratch module lives elsewhere. For a project with no
// go.mod it is just the default module + go directives. Returning a *modfile.File
// (built and de-duplicated by modfile, never string concatenation) lets the std
// wiring AddReplace over any directive the project already has for rei.dev/std,
// eliminating the duplicate-replace class the toolchain rejects (REVIEW.md #17).
func scratchModFile(dir string) (*modfile.File, error) {
	// A package's scratch module is its enclosing Go module (walked up from dir),
	// not the package directory itself — a subdirectory package has no go.mod of its
	// own, and its dependents import it by the module path + relative subpath.
	modRoot, modPath, ok := moduleRoot(dir)
	if !ok {
		return baseModFile(projModulePath)
	}
	mf, err := baseModFile(modPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(modRoot, "go.mod"))
	if err != nil {
		return mf, nil // no module go.mod beyond the path: the default is enough
	}
	src, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return mf, nil
	}
	for _, r := range src.Require {
		if err := mf.AddRequire(r.Mod.Path, r.Mod.Version); err != nil {
			return nil, err
		}
	}
	for _, r := range src.Replace {
		target := r.New.Path
		if modfile.IsDirectoryPath(target) {
			if !filepath.IsAbs(target) {
				target = filepath.Join(modRoot, target)
			}
			if abs, err := filepath.Abs(target); err == nil {
				target = abs // Go requires a replace directory to be rooted
			}
		}
		if err := mf.AddReplace(r.Old.Path, r.Old.Version, target, r.New.Version); err != nil {
			return nil, err
		}
	}
	return mf, nil
}

// scratchGoMod renders the formatted go.mod bytes for the run scratch module.
func scratchGoMod(dir string) ([]byte, error) {
	mf, err := scratchModFile(dir)
	if err != nil {
		return nil, err
	}
	return mf.Format()
}

// ProjectHasErrors reports whether any project-level or per-module diagnostics
// are errors (including the anchored and global project-wide errors).
func ProjectHasErrors(pr *ProjectResult) bool {
	if pr.Bag.HasErrors() || len(pr.globalErrs) > 0 {
		return true
	}
	for _, a := range pr.anchoredErrs {
		if a.bag.HasErrors() {
			return true
		}
	}
	for _, m := range pr.Modules {
		if m.Bag.HasErrors() {
			return true
		}
	}
	return false
}

// RenderProjectDiagnostics renders project-level and per-module diagnostics.
// Anchored project errors render against their own source file (a real caret);
// global conditions render as plain `rei: <message>` lines (REVIEW.md L10).
func RenderProjectDiagnostics(pr *ProjectResult) string {
	var b strings.Builder
	for _, msg := range pr.globalErrs {
		fmt.Fprintf(&b, "rei: %s\n", msg)
	}
	for _, a := range pr.anchoredErrs {
		if a.bag.Count() > 0 {
			b.WriteString(diag.RenderAll(a.file, a.bag))
		}
	}
	if pr.Bag.Count() > 0 {
		b.WriteString(diag.RenderAll(pr.file, pr.Bag))
	}
	for _, m := range pr.Modules {
		if m.Bag.Count() > 0 {
			b.WriteString(diag.RenderAll(m.File, m.Bag))
		}
	}
	return b.String()
}
