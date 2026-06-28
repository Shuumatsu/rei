package driver

// Project (multi-module) builds. A project is a directory of `.rei` files; each
// file is a module compiled to its own Go package, and the module that defines
// `fn main` becomes Go `package main`. A rei `import "mod"` naming a sibling
// module surfaces that module's `pub` functions for cross-module calls. This is
// the M-A core of the module system (rei module → Go package); a single rei file
// remains a one-module project handled by Build/Run.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"

	"rei.dev/codegen"
	"rei.dev/sema"
	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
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
	ifaces      map[string]*sema.ModuleIface // full Go import path -> checked interface
	depProjects []*ProjectResult             // source projects compiled from the active go.work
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

// anchorErrf records a project-level error at a real position within file. It is
// rendered against that file so the caret points at the offending code (a
// duplicate module's definition, an import node) rather than a placeholder.
func (pr *ProjectResult) anchorErrf(file *source.File, pos token.Pos, format string, args ...any) {
	bag := &diag.Bag{}
	bag.Errorf(pos, format, args...)
	pr.anchoredErrs = append(pr.anchoredErrs, anchoredDiag{file: file, bag: bag})
}

// ModuleBuild is one module's compile result.
type ModuleBuild struct {
	Name   string
	GoPath string // output path relative to the project root, e.g. "main.go" or "mathx/mathx.go"
	File   *source.File
	Bag    *diag.Bag
	Go     string // generated Go (empty if a stage before codegen failed)
	DRei   string // serialized .d.rei interface (M-C), for publishing the module
	IsMain bool
}

// modUnit is a discovered module during a project build.
type modUnit struct {
	name       string
	path       string
	file       *source.File
	mod        *ast.Module
	parseBag   *diag.Bag
	isMain     bool
	goPkg      string // Go package name ("main" for the entry, else the module name)
	goImport   string // Go import path of the compiled package
	outPath    string // relative .go output path
	reiImports []reiEdge
}

// reiEdge is a resolved import of a sibling rei module.
type reiEdge struct {
	target string // imported module name
	path   string // import path as written (unquoted); equals target in the flat layout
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
		pr := &ProjectResult{Dir: abs, Bag: &diag.Bag{}, file: source.New(abs, ""), ifaces: map[string]*sema.ModuleIface{}}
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
		pr := &ProjectResult{Dir: abs, Bag: &diag.Bag{}, file: source.New(abs, ""), ifaces: map[string]*sema.ModuleIface{}}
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
		return &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*sema.ModuleIface{}}
	}
	pr := &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*sema.ModuleIface{}}
	defer ctx.leave(dir, pr)

	units, err := discoverModulesMode(dir, includeTests)
	if err != nil {
		pr.globalErrf("%v", err)
		return pr
	}
	if len(units) == 0 {
		pr.globalErrf("no .rei files found in %s", dir)
		return pr
	}

	byName := map[string]*modUnit{}
	for _, u := range units {
		if _, dup := byName[u.name]; dup {
			// Anchor the duplicate at the SECOND definition's file (REVIEW.md L10):
			// the start of its module is the offending site the user must rename.
			// The first definition keeps the name; the duplicate is reported.
			pr.anchorErrf(u.file, modulePos(u.mod), "duplicate module %q", u.name)
			continue
		}
		byName[u.name] = u
	}

	assignBindings(units, pr, projectModulePath(dir))
	resolveEdges(units, byName)

	order, cycle := topoOrder(units, byName)
	if cycle != nil {
		// Anchor the cycle at the import edge that closes it: the import node in the
		// last module of the reported path that names the first (REVIEW.md L10).
		if file, pos, ok := cycleImportSite(byName, cycle); ok {
			pr.anchorErrf(file, pos, "import cycle: %s", strings.Join(cycle, " → "))
		} else {
			pr.globalErrf("import cycle: %s", strings.Join(cycle, " → "))
		}
		return pr
	}

	// External rei dependencies (M-C): imports that are neither siblings nor Go
	// FFI, resolved to their published `.d.rei` interfaces via the project go.mod.
	importPaths := allImportPaths(units)
	reiExtern, depErrs := resolveReiDeps(dir, importPaths)
	for _, e := range depErrs {
		pr.reportDepError(units, e)
	}
	reiSource, sourceErrs := ctx.sourceInterfaces(dir, importPaths)
	for _, e := range sourceErrs {
		pr.reportDepError(units, e)
	}
	maps.Copy(reiExtern, reiSource)
	// Preserve the complete dependency interface closure on the project result.
	// A workspace consumer may need a transitive type exposed by one of this
	// project's public functions without importing that dependency directly.
	maps.Copy(pr.ifaces, reiExtern)

	// Check and emit each module after its dependencies, carrying interfaces
	// forward so cross-module `mod.fn(…)` calls resolve.
	ifaces := map[string]*sema.ModuleIface{}
	for _, u := range order {
		mb := &ModuleBuild{Name: u.name, GoPath: u.outPath, File: u.file, Bag: &diag.Bag{}, IsMain: u.isMain}
		mb.Bag.Merge(u.parseBag)
		if u.mod == nil || u.parseBag.HasErrors() {
			pr.Modules = append(pr.Modules, mb)
			continue
		}

		deps := map[string]*sema.ModuleIface{}
		for _, e := range u.reiImports {
			if iface := ifaces[e.target]; iface != nil {
				deps[e.path] = iface
			}
		}
		// Make the whole external-dependency closure available. The module's
		// direct imports are surfaced fully (callable as `mod.fn`/`mod.T`); the rest
		// of the closure is surfaced types-only by sema, so a type a direct import
		// exposes from a transitive dependency is still inspectable.
		maps.Copy(deps, reiExtern)
		// Resolve FFI imports from the project directory (a project-local Go package
		// is found relative to it), never the process cwd — see REVIEW.md #16. The
		// shared loader caches packages.Load across modules/dep-projects (M4).
		info, iface, sbag := sema.CheckModuleConfig(u.mod, deps, sema.LoadConfig{Dir: dir, Loader: ctx.loader})
		mb.Bag.Merge(sbag)
		iface.GoImportPath = u.goImport
		iface.GoPkgName = u.goPkg
		ifaces[u.name] = iface
		pr.ifaces[u.goImport] = iface

		if !mb.Bag.HasErrors() {
			goSrc, err := codegen.EmitPackage(u.path, u.mod, info, u.goPkg)
			if err != nil {
				mb.Bag.Errorf(token.Pos{}, "%v", err)
			}
			mb.Go = goSrc
			if drei, derr := sema.EmitDRei(iface); derr != nil { // M-C: the module's publishable interface
				mb.Bag.Errorf(token.Pos{}, "cannot serialize module interface: %v", derr)
			} else {
				mb.DRei = drei
			}
		}
		pr.Modules = append(pr.Modules, mb)
	}
	return pr
}

// reportDepError records a dependency-resolution error, anchored at the import
// node that named the failing path when one can be located (REVIEW.md L10),
// otherwise at the placeholder file. A depError remembers its path; any other
// error falls back to the placeholder.
func (pr *ProjectResult) reportDepError(units []*modUnit, e error) {
	if de, ok := errors.AsType[depError](e); ok {
		if file, pos, found := importSite(units, de.path); found {
			pr.anchorErrf(file, pos, "%v", de)
			return
		}
	}
	pr.Bag.Errorf(token.Pos{}, "%v", e)
}

// importSite returns the source file and position of the first import naming path
// across the project's modules, so a dependency error anchors at the offending
// `import "…"` rather than a placeholder :0:0:.
func importSite(units []*modUnit, path string) (*source.File, token.Pos, bool) {
	for _, u := range units {
		if u.mod == nil {
			continue
		}
		for _, imp := range u.mod.Imports {
			if p, err := strconv.Unquote(imp.Path); err == nil && p == path {
				return u.file, posOf(imp), true
			}
		}
	}
	return nil, token.Pos{}, false
}

// cycleImportSite returns the import node closing the reported cycle: the edge in
// the cycle's last module that imports the first (the back-edge topoOrder found).
func cycleImportSite(byName map[string]*modUnit, cycle []string) (*source.File, token.Pos, bool) {
	if len(cycle) < 2 {
		return nil, token.Pos{}, false
	}
	// cycle is [first, …, first]; the edge that closes it is from cycle[len-2] to
	// cycle[len-1] (== cycle[0]).
	from := byName[cycle[len(cycle)-2]]
	to := cycle[len(cycle)-1]
	if from == nil || from.mod == nil {
		return nil, token.Pos{}, false
	}
	for _, imp := range from.mod.Imports {
		if p, err := strconv.Unquote(imp.Path); err == nil && p == to {
			return from.file, posOf(imp), true
		}
	}
	return nil, token.Pos{}, false
}

// modulePos returns the start position of a module's source (its first import or
// declaration), used to anchor a whole-module diagnostic like a duplicate name.
func modulePos(m *ast.Module) token.Pos {
	if m == nil {
		return token.Pos{}
	}
	if len(m.Imports) > 0 {
		return posOf(m.Imports[0])
	}
	if len(m.Decls) > 0 {
		return posOf(m.Decls[0])
	}
	start, _ := m.Span()
	return start
}

// posOf returns the start position of an AST node (mirrors sema.posOf).
func posOf(n ast.Node) token.Pos {
	p, _ := n.Span()
	return p
}

// allImportPaths gathers the unquoted import paths across all modules.
func allImportPaths(units []*modUnit) []string {
	seen := map[string]bool{}
	var paths []string
	for _, u := range units {
		if u.mod == nil {
			continue
		}
		for _, imp := range u.mod.Imports {
			if p, err := strconv.Unquote(imp.Path); err == nil && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// assignBindings sets each module's Go package name, import path, and output
// path, and records the project's entry module (the unique one defining `fn main`)
// on pr so the runner need not re-scan at run time (REVIEW.md L12). The entry is
// Go `package main`.
func assignBindings(units []*modUnit, pr *ProjectResult, base string) {
	var entries []*modUnit
	for _, u := range units {
		if u.isMain {
			entries = append(entries, u)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	switch {
	case len(entries) == 1:
		pr.entryModule = entries[0].name
	case len(entries) > 1:
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.name
		}
		// Anchor at the second entry's module (the first extra `main`) for a real
		// caret; the message lists every offending module.
		pr.anchorErrf(entries[1].file, modulePos(entries[1].mod), "multiple modules define `main`: %s", strings.Join(names, ", "))
	}
	for _, u := range units {
		if u.isMain {
			u.goPkg, u.goImport, u.outPath = "main", base, "main.go"
		} else {
			u.goPkg, u.goImport, u.outPath = u.name, base+"/"+u.name, filepath.Join(u.name, u.name+".go")
		}
	}
}

// resolveEdges records, for each module, the imports that name a sibling module
// (as opposed to a Go FFI package, which sema handles).
func resolveEdges(units []*modUnit, byName map[string]*modUnit) {
	for _, u := range units {
		if u.mod == nil {
			continue
		}
		for _, imp := range u.mod.Imports {
			path, err := strconv.Unquote(imp.Path)
			if err != nil {
				continue // sema reports malformed paths
			}
			if _, ok := byName[path]; ok {
				u.reiImports = append(u.reiImports, reiEdge{target: path, path: path})
			}
		}
	}
}

// topoOrder returns the modules ordered so each follows its dependencies, or the
// nodes of an import cycle if one exists.
func topoOrder(units []*modUnit, byName map[string]*modUnit) (order []*modUnit, cycle []string) {
	const (
		unvisited = 0
		onStack   = 1
		done      = 2
	)
	state := map[string]int{}
	var stack []string
	var visit func(u *modUnit) []string
	visit = func(u *modUnit) []string {
		state[u.name] = onStack
		stack = append(stack, u.name)
		for _, e := range u.reiImports {
			dep := byName[e.target]
			if dep == nil {
				continue
			}
			switch state[e.target] {
			case onStack:
				return cyclePath(stack, e.target)
			case unvisited:
				if c := visit(dep); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[u.name] = done
		order = append(order, u)
		return nil
	}
	sorted := append([]*modUnit{}, units...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })
	for _, u := range sorted {
		if state[u.name] == unvisited {
			if c := visit(u); c != nil {
				return nil, c
			}
		}
	}
	return order, nil
}

func cyclePath(stack []string, target string) []string {
	for i, n := range stack {
		if n == target {
			return append(append([]string{}, stack[i:]...), target)
		}
	}
	return append(append([]string{}, stack...), target)
}

// discoverModules reads and parses every .rei file in dir (one module per file).
func discoverModules(dir string) ([]*modUnit, error) {
	return discoverModulesMode(dir, false)
}

func discoverModulesMode(dir string, includeTests bool) ([]*modUnit, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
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
	units := make([]*modUnit, 0, len(names))
	for _, fname := range names {
		path := filepath.Join(dir, fname)
		f, mod, bag := load(path)
		u := &modUnit{
			name:     strings.TrimSuffix(fname, ".rei"),
			path:     path,
			file:     f,
			mod:      mod,
			parseBag: bag,
		}
		if mod != nil {
			u.isMain = hasMain(mod)
		}
		units = append(units, u)
	}
	return units, nil
}

func hasMain(m *ast.Module) bool {
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok && fn.Name == "main" {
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
func RunProject(ctx context.Context, dir string) (int, *ProjectResult, error) {
	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		return 1, pr, nil
	}
	// The entry module was resolved at build time (REVIEW.md L12); no run-time
	// re-scan. Absence is a project-wide condition, reported as a plain `rei:` line
	// rather than a fake file:0:0: anchor (REVIEW.md L10).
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

	if len(pr.depProjects) > 0 {
		return runWorkspaceBuild(ctx, tmp, pr)
	}

	for _, m := range pr.Modules {
		dst := filepath.Join(tmp, m.GoPath)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return 1, pr, err
		}
		if err := os.WriteFile(dst, []byte(m.Go), 0o644); err != nil {
			return 1, pr, err
		}
	}
	mf, err := scratchModFile(dir)
	if err != nil {
		return 1, pr, err
	}
	srcs := make([]string, 0, len(pr.Modules))
	for _, m := range pr.Modules {
		srcs = append(srcs, m.Go)
	}
	if err := writeScratchMod(tmp, mf, srcs...); err != nil {
		return 1, pr, err
	}

	code, err := buildThenRun(ctx, tmp, tmp, nil)
	return code, pr, err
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
	mf, err := baseModFile(projectModulePath(dir))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return mf, nil // no project go.mod: the default module is enough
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
				target = filepath.Join(dir, target)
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
