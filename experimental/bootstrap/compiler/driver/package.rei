import "rei.bootstrap/compiler/backend/codegen"
import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/base/source"
import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/stdlib"
import "rei.bootstrap/compiler/syntax/parser"
import "rei.bootstrap/compiler/typing/elaborate"
import "rei.bootstrap/compiler/typing/typecheck"
import "rei.bootstrap/core"
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "bytes"
import "golang.org/x/mod/modfile"
import "os"
import "os/exec"
import "path/filepath"
import "runtime"
import "strconv"
import "strings"

pub type SingleResult = {
    file: source::File,
    diags: Slice<diag::Diagnostic>,
    core_mod: Option<core::Module>,
    go_src: String
}

pub type AnchoredDiag = {
    file: source::File,
    diags: Slice<diag::Diagnostic>
}

pub type ModuleBuild = {
    name: String,
    go_path: String,
    file: source::File,
    diags: Slice<diag::Diagnostic>,
    core_mod: core::Module,
    go_src: String,
    drei: String,
    is_main: Bool
}

pub type ProjectResult = {
    dir: String,
    modules: Slice<ModuleBuild>,
    anchored: Slice<AnchoredDiag>,
    global_errs: Slice<String>,
    ifaces: Slice<(String, iface::Module)>,
    dep_projects: Slice<ProjectResult>,
    entry_module: String
}

pub fn is_dir(path: String) -> Bool {
    let (fi, err) = os::stat(path);
    match err {
        .Some(_) -> false,
        .None -> match fi {
            .Some(info) -> info.isDir(),
            .None -> false
        }
    }
}

fn is_file(path: String) -> Bool {
    let (fi, err) = os::stat(path);
    match err {
        .Some(_) -> false,
        .None -> match fi {
            .Some(info) -> !info.isDir(),
            .None -> false
        }
    }
}

fn abs_or_raw(path: String) -> String {
    let (abs, err) = filepath::abs(path);
    match err {
        .None -> abs,
        .Some(_) -> path
    }
}

fn file_dir(path: String) -> String {
    filepath::dir(abs_or_raw(path))
}

fn load_source_file(path: String) -> (source::File, Option<surface::Module>, Slice<diag::Diagnostic>) {
    let (bs, err) = os::readFile(path);
    match err {
        .Some(e) -> {
            let f = source::new_file(path, "");
            (f, None, [diag::err(0, e.error())])
        },
        .None -> {
            let src = string::from_bytes(bs);
            let f = source::new_file(path, src);
            let pout = parser::parse(src);
            (f, Some(pout.module), pout.diags)
        }
    }
}

fn core_pkg_name(m: core::Module) -> String {
    let mains = slice::filter(m.decls, |d| match d.kind {
        .FnDecl { export: _, name, type_params: _, params: _, result: _, body: _ } -> name == "main",
        _ -> false
    });
    if slice::len(mains) > 0 { "main" } else { "reiout" }
}

pub fn check_single(path: String) -> SingleResult {
    let (file, mod_opt, pdiags) = load_source_file(path);
    if diag::has_errors(pdiags) {
        SingleResult { file, diags: pdiags, core_mod: None, go_src: "" }
    } else {
        match mod_opt {
            .None -> SingleResult { file, diags: pdiags, core_mod: None, go_src: "" },
            .Some(m) -> {
                let mut loader = ffi::new_loader();
                let bstd = typecheck::build_builtin_std(&mut loader);
                let (_, _, sdiags) = typecheck::check_file(m, slice::empty(), file_dir(path), &mut loader, &bstd, true);
                SingleResult {
                    file,
                    diags: slice::concat(pdiags, sdiags),
                    core_mod: None,
                    go_src: ""
                }
            }
        }
    }
}

pub fn build_single(path: String) -> SingleResult {
    let (file, mod_opt, pdiags) = load_source_file(path);
    if diag::has_errors(pdiags) {
        SingleResult { file, diags: pdiags, core_mod: None, go_src: "" }
    } else {
        match mod_opt {
            .None -> SingleResult { file, diags: pdiags, core_mod: None, go_src: "" },
            .Some(m) -> {
                let mut loader = ffi::new_loader();
                let bstd = typecheck::build_builtin_std(&mut loader);
                let (cm, lerr, sdiags) = elaborate::elaborate_file(m, slice::empty(), file_dir(path), &mut loader, &bstd, true);
                let diags = slice::concat(pdiags, sdiags);
                if diag::has_errors(diags) {
                    SingleResult { file, diags, core_mod: None, go_src: "" }
                } else {
                    match lerr {
                        .Some(le) -> SingleResult { file, diags: slice::append(diags, diag::err(0, le)), core_mod: None, go_src: "" },
                        .None -> {
                            let lint_errs = core::lint(cm);
                            if slice::len(lint_errs) > 0 {
                                let lds = slice::map(lint_errs, |e| diag::err(0, string::concat("internal core lint: ", e)));
                                SingleResult { file, diags: slice::concat(diags, lds), core_mod: Some(cm), go_src: "" }
                            } else {
                                let go_src = codegen::translate(cm, core_pkg_name(cm));
                                SingleResult { file, diags, core_mod: Some(cm), go_src }
                            }
                        }
                    }
                }
            }
        }
    }
}

pub fn render_single_diagnostics(r: &SingleResult) -> String {
    if slice::len(r.diags) == 0 {
        ""
    } else {
        diag::render_all(r.file, r.diags)
    }
}

pub fn project_has_errors(pr: &ProjectResult) -> Bool {
    if slice::len(pr.global_errs) > 0 {
        true
    } else if slice::len(slice::filter(pr.anchored, |a| diag::has_errors(a.diags))) > 0 {
        true
    } else {
        slice::len(slice::filter(pr.modules, |m| diag::has_errors(m.diags))) > 0
    }
}

pub fn render_project_diagnostics(pr: &ProjectResult) -> String {
    let g_lines = slice::map(pr.global_errs, |msg| string::join(["rei: ", msg, "\n"], ""));
    let a_lines = slice::map(pr.anchored, |a| {
        if slice::len(a.diags) > 0 { diag::render_all(a.file, a.diags) } else { "" }
    });
    let m_lines = slice::map(pr.modules, |m| {
        if slice::len(m.diags) > 0 { diag::render_all(m.file, m.diags) } else { "" }
    });
    string::join(slice::concat(g_lines, slice::concat(a_lines, m_lines)), "")
}

type PackageSources = {
    files: Slice<(String, surface::Module)>,
    srcs: Slice<(String, source::File)>,
    diags: Slice<(String, Slice<diag::Diagnostic>)>,
    order: Slice<String>
}

fn sort_strings(xs: Slice<String>) -> Slice<String> {
    slice::fold(xs, slice::empty(), |acc, s| {
        let lo = slice::filter(acc, |x| x <= s);
        let hi = slice::filter(acc, |x| x > s);
        slice::concat(slice::append(lo, s), hi)
    })
}

fn has_str(xs: Slice<String>, s: String) -> Bool {
    slice::len(slice::filter(xs, |x| x == s)) > 0
}

fn add_str_unique(xs: Slice<String>, s: String) -> Slice<String> {
    if s == "" || has_str(xs, s) { xs } else { slice::append(xs, s) }
}

fn lookup_pair(pairs: Slice<(String, a)>, key: String) -> Option<a> {
    let found = slice::filter(pairs, |p| p.0 == key);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

fn set_pair(pairs: Slice<(String, a)>, key: String, val: a) -> Slice<(String, a)> {
    let without = slice::filter(pairs, |p| p.0 != key);
    slice::append(without, (key, val))
}

fn discover_package_files(dir: String, include_tests: Bool) -> Result<PackageSources, String> {
    let (entries, err) = os::readDir(dir);
    match err {
        .Some(e) -> Err(e.error()),
        .None -> {
            let names0 = slice::fold(entries, (slice::empty() : Slice<String>), |acc, de| {
                if de.isDir() {
                    acc
                } else {
                    let nm = de.name();
                    if !strings::hasSuffix(nm, ".rei") {
                        acc
                    } else if !include_tests && strings::hasSuffix(nm, "_test.rei") {
                        acc
                    } else {
                        slice::append(acc, nm)
                    }
                }
            });
            let names = sort_strings(names0);
            let mut files = (slice::empty() : Slice<(String, surface::Module)>);
            let mut srcs = (slice::empty() : Slice<(String, source::File)>);
            let mut diags = (slice::empty() : Slice<(String, Slice<diag::Diagnostic>)>);
            let mut order = (slice::empty() : Slice<String>);

            let _ = slice::fold(names, (), |_, fname| {
                let stem = strings::trimSuffix(fname, ".rei");
                let (f, mod_opt, ds) = load_source_file(filepath::join(dir, fname));
                match mod_opt {
                    .Some(m) -> { files = slice::append(files, (stem, m)); },
                    .None -> ()
                };
                srcs = slice::append(srcs, (stem, f));
                diags = slice::append(diags, (stem, ds));
                order = slice::append(order, stem);
            });
            Ok(PackageSources { files, srcs, diags, order })
        }
    }
}

fn has_main_fn(m: surface::Module) -> Bool {
    slice::len(slice::filter(m.decls, |d| match d.kind {
        .FnDecl { is_pub: _, name, params: _, result: _, where_: _, body: _ } -> name == "main",
        _ -> false
    })) > 0
}

fn main_stem(ps: &PackageSources) -> String {
    slice::fold(ps.order, "", |hit, stem| {
        if hit != "" {
            hit
        } else {
            match lookup_pair(ps.files, stem) {
                .Some(m) -> if has_main_fn(m) { stem } else { "" },
                .None -> ""
            }
        }
    })
}

fn package_import_paths(ps: &PackageSources) -> Slice<String> {
    slice::fold(ps.order, slice::empty(), |acc, stem| {
        match lookup_pair(ps.files, stem) {
            .None -> acc,
            .Some(m) -> slice::fold(m.imports, acc, |a2, imp| {
                let (unq, err) = strconv::unquote(imp.path);
                match err {
                    .Some(_) -> a2,
                    .None -> if has_str(ps.order, unq) { a2 } else { add_str_unique(a2, unq) }
                }
            })
        }
    })
}

fn dir_has_rei(dir: String) -> Bool {
    let (entries, err) = os::readDir(dir);
    match err {
        .Some(_) -> false,
        .None -> slice::len(slice::filter(entries, |de| !de.isDir() && strings::hasSuffix(de.name(), ".rei"))) > 0
    }
}

fn find_up_loop(cur: String, name: String) -> String {
    let candidate = filepath::join(cur, name);
    if is_file(candidate) {
        candidate
    } else {
        let parent = filepath::dir(cur);
        if parent == cur { "" } else { find_up_loop(parent, name) }
    }
}

fn find_up(dir: String, name: String) -> String {
    find_up_loop(abs_or_raw(dir), name)
}

fn module_root_loop(cur: String) -> Option<(String, String)> {
    let gomod_path = filepath::join(cur, "go.mod");
    let (data, err) = os::readFile(gomod_path);
    let mp = match err {
        .None -> modfile::modulePath(data),
        .Some(_) -> ""
    };
    if mp != "" {
        Some((cur, mp))
    } else {
        let parent = filepath::dir(cur);
        if parent == cur { None } else { module_root_loop(parent) }
    }
}

fn module_root(dir: String) -> Option<(String, String)> {
    module_root_loop(dir)
}

fn package_import_path(dir: String) -> String {
    match module_root(dir) {
        .None -> "reimain",
        .Some((root, mp)) -> {
            let (rel, err) = filepath::rel(root, dir);
            match err {
                .Some(_) -> mp,
                .None -> if rel == "." {
                    mp
                } else {
                    string::join([mp, "/", filepath::toSlash(rel)], "")
                }
            }
        }
    }
}

fn last_seg(path: String) -> String {
    let slash = strings::lastIndexByte(path, '/');
    if slash >= 0 { string::from_bytes(string::as_bytes(path)[slash + 1..]) } else { path }
}

fn go_pkg_sanitize(bs: Slice<Byte>, idx: Int, acc: Slice<Byte>) -> Slice<Byte> {
    if idx >= slice::len(bs) {
        acc
    } else {
        let c = bs[idx];
        let ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_';
        let out_c = if ok { c } else { '_' };
        go_pkg_sanitize(bs, idx + 1, slice::append(acc, out_c))
    }
}

fn go_package_name(seg: String) -> String {
    let clean = go_pkg_sanitize(string::as_bytes(seg), 0, slice::empty());
    if slice::len(clean) == 0 {
        "pkg"
    } else if clean[0] >= '0' && clean[0] <= '9' {
        string::concat("p", string::from_bytes(clean))
    } else {
        string::from_bytes(clean)
    }
}

fn walk_rei_dirs(root: String, cur: String, targets: Slice<(String, String)>) -> Result<Slice<(String, String)>, String> {
    let t1 = if dir_has_rei(cur) {
        let ip = package_import_path(cur);
        match lookup_pair(targets, ip) {
            .Some(prev) -> if prev != cur {
                Err(string::join(["workspace package \"", ip, "\" is provided by both ", prev, " and ", cur], ""))
            } else {
                Ok(targets)
            },
            .None -> Ok(set_pair(targets, ip, cur))
        }
    } else {
        Ok(targets)
    };
    use cur_targets <- result::try(t1);
    let (entries, err) = os::readDir(cur);
    match err {
        .Some(e) -> Err(e.error()),
        .None -> slice::fold(entries, Ok(cur_targets), |acc_res, de| {
            use acc <- result::try(acc_res);
            if !de.isDir() {
                Ok(acc)
            } else {
                let nm = de.name();
                if nm == "vendor" || nm == "testdata" || strings::hasPrefix(nm, ".") {
                    Ok(acc)
                } else {
                    walk_rei_dirs(root, filepath::join(cur, nm), acc)
                }
            }
        })
    }
}

fn split_lines(text: String) -> Slice<String> {
    strings::split(text, "\n")
}

fn strip_line_comment(line: String) -> String {
    let idx = strings::index(line, "//");
    let head = if idx >= 0 { string::from_bytes(string::as_bytes(line)[..idx]) } else { line };
    strings::trimSpace(head)
}

fn unquote_or_raw(s: String) -> String {
    let (u, err) = strconv::unquote(s);
    match err { .None -> u, .Some(_) -> s }
}

fn parse_work_uses(text: String) -> Slice<String> {
    let (_, out) = slice::fold(split_lines(text), (false, (slice::empty() : Slice<String>)), |(in_block, acc), raw_line| {
        let line = strip_line_comment(raw_line);
        if line == "" {
            (in_block, acc)
        } else if in_block {
            if line == ")" {
                (false, acc)
            } else {
                let fields = strings::fields(line);
                if slice::len(fields) > 0 {
                    (true, slice::append(acc, unquote_or_raw(fields[0])))
                } else {
                    (true, acc)
                }
            }
        } else {
            let fields = strings::fields(line);
            if slice::len(fields) >= 2 && fields[0] == "use" {
                if fields[1] == "(" {
                    (true, acc)
                } else {
                    (false, slice::append(acc, unquote_or_raw(fields[1])))
                }
            } else {
                (false, acc)
            }
        }
    });
    out
}

type ModRequire = { path: String, version: String }
type ModReplace = { old_path: String, old_ver: String, new_path: String, new_ver: String }
type ParsedGoMod = { requires: Slice<ModRequire>, replaces: Slice<ModReplace> }

fn parse_replace_fields(fs: Slice<String>) -> Option<ModReplace> {
    let (_, arrow_idx) = slice::fold(fs, (0, -1), |(i, hit), tok| {
        if hit >= 0 { (i + 1, hit) } else if tok == "=>" { (i + 1, i) } else { (i + 1, -1) }
    });
    if arrow_idx <= 0 || arrow_idx + 1 >= slice::len(fs) {
        None
    } else {
        let old_p = unquote_or_raw(fs[0]);
        let old_v = if arrow_idx >= 2 { fs[1] } else { "" };
        let new_p = unquote_or_raw(fs[arrow_idx + 1]);
        let new_v = if arrow_idx + 2 < slice::len(fs) { fs[arrow_idx + 2] } else { "" };
        Some(ModReplace { old_path: old_p, old_ver: old_v, new_path: new_p, new_ver: new_v })
    }
}

fn parse_gomod_text(text: String) -> ParsedGoMod {
    let (_, reqs, reps) = slice::fold(
        split_lines(text),
        ("", (slice::empty() : Slice<ModRequire>), (slice::empty() : Slice<ModReplace>)),
        |(blk, rq_acc, rp_acc), raw_line| {
            let line = strip_line_comment(raw_line);
            if line == "" {
                (blk, rq_acc, rp_acc)
            } else if blk != "" {
                if line == ")" {
                    ("", rq_acc, rp_acc)
                } else {
                    let fs = strings::fields(line);
                    if blk == "require" && slice::len(fs) >= 2 {
                        (blk, slice::append(rq_acc, ModRequire { path: unquote_or_raw(fs[0]), version: fs[1] }), rp_acc)
                    } else if blk == "replace" {
                        match parse_replace_fields(fs) {
                            .Some(rp) -> (blk, rq_acc, slice::append(rp_acc, rp)),
                            .None -> (blk, rq_acc, rp_acc)
                        }
                    } else {
                        (blk, rq_acc, rp_acc)
                    }
                }
            } else {
                let fs = strings::fields(line);
                if slice::len(fs) >= 2 && fs[0] == "require" {
                    if fs[1] == "(" {
                        ("require", rq_acc, rp_acc)
                    } else if slice::len(fs) >= 3 {
                        ("", slice::append(rq_acc, ModRequire { path: unquote_or_raw(fs[1]), version: fs[2] }), rp_acc)
                    } else {
                        ("", rq_acc, rp_acc)
                    }
                } else if slice::len(fs) >= 2 && fs[0] == "replace" {
                    if fs[1] == "(" {
                        ("replace", rq_acc, rp_acc)
                    } else {
                        match parse_replace_fields(fs[1..]) {
                            .Some(rp) -> ("", rq_acc, slice::append(rp_acc, rp)),
                            .None -> ("", rq_acc, rp_acc)
                        }
                    }
                } else {
                    ("", rq_acc, rp_acc)
                }
            }
        }
    );
    ParsedGoMod { requires: reqs, replaces: reps }
}

fn load_workspace(dir: String) -> Result<Slice<(String, String)>, String> {
    let work_path = find_up(dir, "go.work");
    if work_path == "" {
        Ok(slice::empty())
    } else {
        let (data, err) = os::readFile(work_path);
        match err {
            .Some(e) -> Err(e.error()),
            .None -> {
                let base_dir = filepath::dir(work_path);
                let use_paths = parse_work_uses(string::from_bytes(data));
                slice::fold(use_paths, Ok(slice::empty()), |acc_res, up| {
                    use acc <- result::try(acc_res);
                    let raw_root = if filepath::isAbs(up) { up } else { filepath::join(base_dir, up) };
                    let root = abs_or_raw(raw_root);
                    walk_rei_dirs(root, root, acc)
                })
            }
        }
    }
}

fn sub_path(import_path: String, mod_path: String) -> String {
    strings::trimPrefix(strings::trimPrefix(import_path, mod_path), "/")
}

fn module_cache() -> String {
    let c = os::getenv("GOMODCACHE");
    if c != "" {
        c
    } else {
        let gp = os::getenv("GOPATH");
        if gp != "" { filepath::join(gp, "pkg/mod") } else { "" }
    }
}

fn dep_dir(proj_dir: String, gm: &ParsedGoMod, import_path: String) -> String {
    let from_replace = slice::fold(gm.replaces, "", |hit, r| {
        if hit != "" {
            hit
        } else if import_path == r.old_path || strings::hasPrefix(import_path, string::concat(r.old_path, "/")) {
            let repl0 = r.new_path;
            if !modfile::isDirectoryPath(repl0) {
                ""
            } else {
                let repl = if filepath::isAbs(repl0) { repl0 } else { filepath::join(proj_dir, repl0) };
                filepath::join(repl, sub_path(import_path, r.old_path))
            }
        } else {
            ""
        }
    });
    if from_replace != "" {
        from_replace
    } else {
        let cache = module_cache();
        if cache == "" {
            ""
        } else {
            slice::fold(gm.requires, "", |hit, req| {
                if hit != "" {
                    hit
                } else if import_path == req.path || strings::hasPrefix(import_path, string::concat(req.path, "/")) {
                    let vdir = string::join([req.path, "@", req.version], "");
                    filepath::join(filepath::join(cache, vdir), sub_path(import_path, req.path))
                } else {
                    ""
                }
            })
        }
    }
}

fn looks_like_drei_loop(s: String) -> Bool {
    let trimmed = strings::trimSpace(s);
    if strings::hasPrefix(trimmed, ";") {
        let nl = strings::indexByte(trimmed, '\n');
        if nl < 0 { false } else { looks_like_drei_loop(string::from_bytes(string::as_bytes(trimmed)[nl + 1..])) }
    } else {
        strings::hasPrefix(trimmed, "(module")
    }
}

fn resolve_rei_deps_queue(
    proj_dir: String,
    gm: &ParsedGoMod,
    queue: Slice<String>,
    seen: Slice<String>,
    out: Slice<(String, iface::Module)>,
    errs: Slice<String>
) -> (Slice<(String, iface::Module)>, Slice<String>) {
    if slice::len(queue) == 0 {
        (out, errs)
    } else {
        let ip = queue[0];
        let rest_q = queue[1..];
        if has_str(seen, ip) {
            resolve_rei_deps_queue(proj_dir, gm, rest_q, seen, out, errs)
        } else {
            let seen2 = add_str_unique(seen, ip);
            let ddir = dep_dir(proj_dir, gm, ip);
            if ddir == "" {
                resolve_rei_deps_queue(proj_dir, gm, rest_q, seen2, out, errs)
            } else {
                let base = last_seg(ip);
                let drei_file = filepath::join(ddir, string::concat(base, ".d.rei"));
                let (bs, rerr) = os::readFile(drei_file);
                match rerr {
                    .Some(_) -> resolve_rei_deps_queue(proj_dir, gm, rest_q, seen2, out, errs),
                    .None -> {
                        let text = string::from_bytes(bs);
                        match iface::load(text) {
                            .Err(le) -> {
                                let errs2 = if looks_like_drei_loop(text) {
                                    slice::append(errs, string::join(["rei dependency \"", ip, "\": invalid interface ", base, ".d.rei: ", le], ""))
                                } else {
                                    errs
                                };
                                resolve_rei_deps_queue(proj_dir, gm, rest_q, seen2, out, errs2)
                            },
                            .Ok(loaded0) -> {
                                let loaded = if loaded0.go_import_path == "" { { ..loaded0, go_import_path: ip } } else { loaded0 };
                                let out2 = set_pair(out, ip, loaded);
                                let next_q = slice::concat(rest_q, loaded.deps);
                                resolve_rei_deps_queue(proj_dir, gm, next_q, seen2, out2, errs)
                            }
                        }
                    }
                }
            }
        }
    }
}

fn resolve_rei_deps(proj_dir: String, import_paths: Slice<String>) -> (Slice<(String, iface::Module)>, Slice<String>) {
    let (data, err) = os::readFile(filepath::join(proj_dir, "go.mod"));
    match err {
        .Some(_) -> (slice::empty(), slice::empty()),
        .None -> {
            let gm = parse_gomod_text(string::from_bytes(data));
            resolve_rei_deps_queue(proj_dir, &gm, import_paths, slice::empty(), slice::empty(), slice::empty())
        }
    }
}

type BuildCtx = {
    ws_targets: Slice<(String, String)>,
    building: Slice<String>,
    stack: Slice<String>,
    built: Slice<(String, ProjectResult)>,
    finish_order: Slice<String>,
    cycle_err: String,
    loader: ffi::Loader,
    bstd: typecheck::BuiltinStd
}

fn merge_ifaces(base: Slice<(String, iface::Module)>, extra: Slice<(String, iface::Module)>) -> Slice<(String, iface::Module)> {
    slice::fold(extra, base, |acc, p| set_pair(acc, p.0, p.1))
}

fn empty_project_result(dir: String) -> ProjectResult {
    ProjectResult {
        dir,
        modules: slice::empty(),
        anchored: slice::empty(),
        global_errs: slice::empty(),
        ifaces: slice::empty(),
        dep_projects: slice::empty(),
        entry_module: ""
    }
}

fn build_project_mode(ctx: &mut BuildCtx, dir: String, include_tests: Bool) -> ProjectResult {
    match lookup_pair(ctx.built, dir) {
        .Some(cached) -> cached,
        .None -> if has_str(ctx.building, dir) {
            if ctx.cycle_err == "" {
                ctx.cycle_err = string::concat("workspace import cycle involving ", package_import_path(dir));
            };
            empty_project_result(dir)
        } else {
            ctx.building = add_str_unique(ctx.building, dir);
            ctx.stack = slice::append(ctx.stack, dir);

            let pr = match discover_package_files(dir, include_tests) {
                .Err(e) -> { ..empty_project_result(dir), global_errs: [e] },
                .Ok(ps) -> if slice::len(ps.order) == 0 {
                    { ..empty_project_result(dir), global_errs: [string::concat("no .rei files found in ", dir)] }
                } else {
                    let import_paths = package_import_paths(&ps);
                    let mut rei_extern = (slice::empty() : Slice<(String, iface::Module)>);
                    let mut proj_diags = (slice::empty() : Slice<diag::Diagnostic>);

                    let external = match module_root(dir) {
                        .None -> import_paths,
                        .Some((root_dir, mod_path)) -> slice::fold(import_paths, (slice::empty() : Slice<String>), |ext_acc, ip| {
                            if ip != mod_path && !strings::hasPrefix(ip, string::concat(mod_path, "/")) {
                                slice::append(ext_acc, ip)
                            } else {
                                let sub = if ip == mod_path {
                                    root_dir
                                } else {
                                    let rel = strings::trimPrefix(ip, string::concat(mod_path, "/"));
                                    filepath::join(root_dir, filepath::fromSlash(rel))
                                };
                                if sub == dir {
                                    ext_acc
                                } else if !dir_has_rei(sub) {
                                    slice::append(ext_acc, ip)
                                } else {
                                    let dep = build_project_mode(ctx, sub, false);
                                    if project_has_errors(&dep) {
                                        proj_diags = slice::append(proj_diags, diag::err(0, string::join(["in-module dependency \"", ip, "\" failed to build"], "")));
                                    } else {
                                        rei_extern = merge_ifaces(rei_extern, dep.ifaces);
                                    };
                                    ext_acc
                                }
                            }
                        })
                    };

                    let (dep_extern, dep_errs) = resolve_rei_deps(dir, external);
                    let _ = slice::fold(dep_errs, (), |_, de| {
                        proj_diags = slice::append(proj_diags, diag::err(0, de));
                    });
                    rei_extern = merge_ifaces(rei_extern, dep_extern);

                    let _ = slice::fold(external, (), |_, ip| {
                        match lookup_pair(ctx.ws_targets, ip) {
                            .None -> (),
                            .Some(tdir) -> if tdir != dir {
                                let dep = build_project_mode(ctx, tdir, false);
                                if project_has_errors(&dep) {
                                    proj_diags = slice::append(proj_diags, diag::err(0, string::join(["workspace dependency \"", ip, "\" failed"], "")));
                                } else {
                                    rei_extern = merge_ifaces(rei_extern, dep.ifaces);
                                };
                            }
                        }
                    });

                    let mut anchored = (slice::empty() : Slice<AnchoredDiag>);
                    let mut has_err = diag::has_errors(proj_diags);
                    if slice::len(proj_diags) > 0 {
                        anchored = slice::append(anchored, AnchoredDiag {
                            file: source::new_file(dir, ""),
                            diags: proj_diags
                        });
                    };

                    let _ = slice::fold(ps.order, (), |_, stem| {
                        let ds = option::or(lookup_pair(ps.diags, stem), slice::empty());
                        if diag::has_errors(ds) { has_err = true; };
                        if slice::len(ds) > 0 {
                            match lookup_pair(ps.srcs, stem) {
                                .Some(sf) -> { anchored = slice::append(anchored, AnchoredDiag { file: sf, diags: ds }); },
                                .None -> ()
                            };
                        };
                    });

                    let m_stem = main_stem(&ps);
                    let is_main = m_stem != "";
                    let go_import = package_import_path(dir);
                    let pkg_name = if is_main { "main" } else { go_package_name(last_seg(go_import)) };
                    let out_path = if is_main { "main.go" } else { filepath::join(pkg_name, string::concat(pkg_name, ".go")) };
                    let rep_stem = if is_main { m_stem } else { ps.order[0] };
                    let rep_file = option::or(lookup_pair(ps.srcs, rep_stem), source::new_file(dir, ""));

                    let elab = elaborate::elaborate_package_files(ps.files, rei_extern, dir, &mut ctx.loader, &ctx.bstd);
                    let _ = slice::fold(ps.order, (), |_, stem| {
                        let fds = option::or(lookup_pair(elab.diags, stem), slice::empty());
                        if diag::has_errors(fds) { has_err = true; };
                        if slice::len(fds) > 0 {
                            match lookup_pair(ps.srcs, stem) {
                                .Some(sf) -> { anchored = slice::append(anchored, AnchoredDiag { file: sf, diags: fds }); },
                                .None -> ()
                            };
                        };
                    });

                    let pkg_iface = { ..elab.pkg_iface, go_import_path: go_import, go_pkg_name: pkg_name, same_package: false };
                    let pr_ifaces = set_pair(rei_extern, go_import, pkg_iface);

                    let mut mb_diags = (slice::empty() : Slice<diag::Diagnostic>);
                    let mut go_src = "";
                    let mut drei = "";
                    if !has_err {
                        match elab.lift_err {
                            .Some(le) -> { mb_diags = [diag::err(0, le)]; },
                            .None -> {
                                let lint_errs = core::lint(elab.core_mod);
                                if slice::len(lint_errs) > 0 {
                                    mb_diags = slice::map(lint_errs, |e| diag::err(0, string::concat("internal core lint: ", e)));
                                } else {
                                    go_src = codegen::translate(elab.core_mod, pkg_name);
                                };
                            }
                        };
                        drei = iface::emit(pkg_iface);
                    };

                    let mb = ModuleBuild {
                        name: pkg_name,
                        go_path: out_path,
                        file: rep_file,
                        diags: mb_diags,
                        core_mod: elab.core_mod,
                        go_src,
                        drei,
                        is_main
                    };

                    ProjectResult {
                        dir,
                        modules: [mb],
                        anchored,
                        global_errs: slice::empty(),
                        ifaces: pr_ifaces,
                        dep_projects: slice::empty(),
                        entry_module: if is_main { "main" } else { "" }
                    }
                }
            };

            ctx.building = slice::filter(ctx.building, |d| d != dir);
            let sn = slice::len(ctx.stack);
            if sn > 0 { ctx.stack = ctx.stack[..sn - 1]; };
            ctx.built = set_pair(ctx.built, dir, pr);
            ctx.finish_order = slice::append(ctx.finish_order, dir);
            pr
        }
    }
}

fn build_project_entry(dir: String, include_tests: Bool) -> ProjectResult {
    let abs = abs_or_raw(dir);
    match load_workspace(abs) {
        .Err(we) -> { ..empty_project_result(abs), global_errs: [string::concat("cannot load Go workspace: ", we)] },
        .Ok(ws_targets) -> {
            let mut loader = ffi::new_loader();
            let bstd = typecheck::build_builtin_std(&mut loader);
            let mut ctx = BuildCtx {
                ws_targets,
                building: slice::empty(),
                stack: slice::empty(),
                built: slice::empty(),
                finish_order: slice::empty(),
                cycle_err: "",
                loader,
                bstd
            };
            let pr0 = build_project_mode(&mut ctx, abs, include_tests);
            let deps = slice::fold(ctx.finish_order, (slice::empty() : Slice<ProjectResult>), |acc, fdir| {
                if fdir == abs {
                    acc
                } else {
                    match lookup_pair(ctx.built, fdir) {
                        .Some(dp) -> slice::append(acc, dp),
                        .None -> acc
                    }
                }
            });
            let g_errs = if ctx.cycle_err != "" {
                slice::append(pr0.global_errs, ctx.cycle_err)
            } else {
                pr0.global_errs
            };
            { ..pr0, dep_projects: deps, global_errs: g_errs }
        }
    }
}

pub fn build_project(dir: String) -> ProjectResult {
    build_project_entry(dir, false)
}

pub fn build_project_tests(dir: String) -> ProjectResult {
    build_project_entry(dir, true)
}

fn new_scratch(pattern: String) -> Result<String, String> {
    let (raw_dir, err) = os::mkdirTemp("", pattern);
    match err {
        .Some(e) -> Err(e.error()),
        .None -> {
            let (real, rerr) = filepath::evalSymlinks(raw_dir);
            match rerr {
                .None -> Ok(real),
                .Some(_) -> Ok(raw_dir)
            }
        }
    }
}

fn write_text_file(path: String, text: String) -> Result<Unit, String> {
    match os::mkdirAll(filepath::dir(path), 493) {
        .Some(e) -> Err(e.error()),
        .None -> match os::writeFile(path, string::as_bytes(text), 420) {
            .Some(we) -> Err(we.error()),
            .None -> Ok(())
        }
    }
}

pub fn materialize_std(dir: String) -> Result<Unit, String> {
    let mut loader = ffi::new_loader();
    let bstd = typecheck::build_builtin_std(&mut loader);
    let gomod = "module rei.dev/std\n\ngo 1.27\n";
    use _ <- result::try(write_text_file(filepath::join(dir, "go.mod"), gomod));

    use _ <- result::try(slice::fold(stdlib::modules(), Ok(()), |acc, m| {
        use _ <- result::try(acc);
        let (cm, lerr, ds) = elaborate::elaborate_file(m.ast, slice::empty(), "", &mut loader, &bstd, false);
        if diag::has_errors(ds) {
            Err(string::concat("internal: stdlib module failed to check: ", m.name))
        } else {
            match lerr {
                .Some(le) -> Err(le),
                .None -> {
                    let go_src = codegen::translate(cm, m.name);
                    let rel = filepath::join(m.name, string::concat(m.name, ".go"));
                    write_text_file(filepath::join(dir, rel), go_src)
                }
            }
        }
    }));

    use _ <- result::try(slice::fold(stdlib::libraries(), Ok(()), |acc, lib| {
        use _ <- result::try(acc);
        let (cm, lerr, ds) = elaborate::elaborate_file(lib.ast, slice::empty(), "", &mut loader, &bstd, true);
        if diag::has_errors(ds) {
            Err(string::concat("internal: stdlib library failed to check: ", lib.import_path))
        } else {
            match lerr {
                .Some(le) -> Err(le),
                .None -> {
                    let go_src = codegen::translate(cm, lib.name);
                    let rel = filepath::join(lib.name, string::concat(lib.name, ".go"));
                    write_text_file(filepath::join(dir, rel), go_src)
                }
            }
        }
    }));

    use _ <- result::try(write_text_file(filepath::join(dir, "goffi/goffi.go"), stdlib::goffi_go_source()));
    write_text_file(filepath::join(dir, "tuple/tuple.go"), stdlib::tuple_go_source())
}

fn uses_std(srcs: Slice<String>) -> Bool {
    slice::len(slice::filter(srcs, |s| strings::contains(s, "\"rei.dev/std"))) > 0
}

fn build_scratch_gomod(dir: String, include_std: Bool) -> String {
    let (mod_root, mod_path) = match module_root(dir) {
        .Some(pair) -> pair,
        .None -> ("", "reimain")
    };
    let mut req_lines = (slice::empty() : Slice<String>);
    let mut rep_lines = (slice::empty() : Slice<String>);

    if mod_root != "" {
        let (data, err) = os::readFile(filepath::join(mod_root, "go.mod"));
        match err {
            .Some(_) -> (),
            .None -> {
                let gm = parse_gomod_text(string::from_bytes(data));
                let _ = slice::fold(gm.requires, (), |_, r| {
                    if !(include_std && r.path == "rei.dev/std") {
                        req_lines = slice::append(req_lines, string::join(["require ", r.path, " ", r.version, "\n"], ""));
                    };
                });
                let _ = slice::fold(gm.replaces, (), |_, rp| {
                    if !(include_std && rp.old_path == "rei.dev/std") {
                        let tgt0 = rp.new_path;
                        let tgt = if modfile::isDirectoryPath(tgt0) {
                            let joined = if filepath::isAbs(tgt0) { tgt0 } else { filepath::join(mod_root, tgt0) };
                            abs_or_raw(joined)
                        } else {
                            tgt0
                        };
                        let old_s = if rp.old_ver != "" { string::join([rp.old_path, " ", rp.old_ver], "") } else { rp.old_path };
                        let new_s = if rp.new_ver != "" { string::join([tgt, " ", rp.new_ver], "") } else { tgt };
                        rep_lines = slice::append(rep_lines, string::join(["replace ", old_s, " => ", new_s, "\n"], ""));
                    };
                });
            }
        };
    };

    if include_std {
        req_lines = slice::append(req_lines, "require rei.dev/std v0.0.0\n");
        rep_lines = slice::append(rep_lines, "replace rei.dev/std => ./.reistd\n");
    };

    string::join([
        "module ", mod_path, "\n\ngo 1.27\n\n",
        string::join(req_lines, ""),
        string::join(rep_lines, "")
    ], "")
}

fn copy_module_go_packages(mod_root: String, cur: String, dst_root: String) -> Result<Unit, String> {
    let copy_here = if dir_has_rei(cur) {
        Ok(())
    } else {
        let (entries, err) = os::readDir(cur);
        match err {
            .Some(e) -> Err(e.error()),
            .None -> {
                let (rel, rerr) = filepath::rel(mod_root, cur);
                let target_dir = match rerr {
                    .None -> filepath::join(dst_root, rel),
                    .Some(_) -> dst_root
                };
                slice::fold(entries, Ok(()), |acc, de| {
                    use _ <- result::try(acc);
                    if de.isDir() {
                        Ok(())
                    } else {
                        let nm = de.name();
                        if !strings::hasSuffix(nm, ".go") || strings::hasSuffix(nm, "_test.go") {
                            Ok(())
                        } else {
                            let (bs, ferr) = os::readFile(filepath::join(cur, nm));
                            match ferr {
                                .Some(fe) -> Err(fe.error()),
                                .None -> write_text_file(filepath::join(target_dir, nm), string::from_bytes(bs))
                            }
                        }
                    }
                })
            }
        }
    };
    use _ <- result::try(copy_here);
    let (entries, err) = os::readDir(cur);
    match err {
        .Some(e) -> Err(e.error()),
        .None -> slice::fold(entries, Ok(()), |acc, de| {
            use _ <- result::try(acc);
            if !de.isDir() {
                Ok(())
            } else {
                let nm = de.name();
                if nm == "vendor" || nm == "testdata" || strings::hasPrefix(nm, ".") {
                    Ok(())
                } else {
                    let sub = filepath::join(cur, nm);
                    if is_file(filepath::join(sub, "go.mod")) {
                        Ok(())
                    } else {
                        copy_module_go_packages(mod_root, sub, dst_root)
                    }
                }
            }
        })
    }
}

fn materialize_single_project_scratch(tmp: String, pr: &ProjectResult) -> Result<String, String> {
    let build_dir = match module_root(pr.dir) {
        .None -> Ok(tmp),
        .Some((mod_root, _)) -> {
            use _ <- result::try(copy_module_go_packages(mod_root, mod_root, tmp));
            let (rel, rerr) = filepath::rel(mod_root, pr.dir);
            match rerr {
                .None -> if rel == "." { Ok(tmp) } else { Ok(filepath::join(tmp, rel)) },
                .Some(_) -> Ok(tmp)
            }
        }
    };
    use bdir <- result::try(build_dir);
    use _ <- result::try(slice::fold(pr.modules, Ok(()), |acc, m| {
        use _ <- result::try(acc);
        let dst = if bdir == tmp {
            filepath::join(tmp, m.go_path)
        } else {
            filepath::join(bdir, filepath::base(m.go_path))
        };
        write_text_file(dst, m.go_src)
    }));
    let srcs = slice::map(pr.modules, |m| m.go_src);
    let inc_std = uses_std(srcs);
    use _ <- result::try(if inc_std { materialize_std(filepath::join(tmp, ".reistd")) } else { Ok(()) });
    use _ <- result::try(write_text_file(filepath::join(tmp, "go.mod"), build_scratch_gomod(pr.dir, inc_std)));
    Ok(bdir)
}

fn prepare_workspace_scratch(tmp: String, pr: &ProjectResult) -> Result<(String, Slice<String>), String> {
    let projects = slice::append(pr.dep_projects, *pr);
    let mut mod_dirs = (slice::empty() : Slice<(String, (String, String))>);
    let mut uses = (slice::empty() : Slice<String>);
    let mut all_go = (slice::empty() : Slice<String>);
    let mut current_dir = "";

    let write_res = slice::fold(projects, Ok(()), |acc, proj| {
        use _ <- result::try(acc);
        let (root, mod_path, has_mod) = match module_root(proj.dir) {
            .Some((r, mp)) -> (r, mp, true),
            .None -> (proj.dir, "reimain", false)
        };
        let (ms_dir, ms_root, is_new) = match lookup_pair(mod_dirs, mod_path) {
            .Some((d, r)) -> (d, r, false),
            .None -> {
                let d = filepath::join(tmp, string::concat("mod", strconv::itoa(slice::len(mod_dirs))));
                mod_dirs = slice::append(mod_dirs, (mod_path, (d, root)));
                uses = slice::append(uses, d);
                (d, root, true)
            }
        };
        use _ <- result::try(if is_new && has_mod { copy_module_go_packages(root, root, ms_dir) } else { Ok(()) });
        use _ <- result::try(write_text_file(filepath::join(ms_dir, "go.mod"), build_scratch_gomod(proj.dir, false)));
        let (rel, rerr) = filepath::rel(ms_root, proj.dir);
        let pkg_dir = match rerr {
            .None -> filepath::join(ms_dir, rel),
            .Some(_) -> ms_dir
        };
        use _ <- result::try(slice::fold(proj.modules, Ok(()), |macc, m| {
            use _ <- result::try(macc);
            all_go = slice::append(all_go, m.go_src);
            write_text_file(filepath::join(pkg_dir, filepath::base(m.go_path)), m.go_src)
        }));
        if proj.dir == pr.dir {
            current_dir = pkg_dir;
        };
        Ok(())
    });
    use _ <- result::try(write_res);

    let std_step = if uses_std(all_go) {
        let std_dir = filepath::join(tmp, ".reistd");
        use _ <- result::try(materialize_std(std_dir));
        uses = slice::append(uses, std_dir);
        Ok(())
    } else {
        Ok(())
    };
    use _ <- result::try(std_step);

    let sorted_uses = sort_strings(uses);
    let use_lines = slice::map(sorted_uses, |u| string::join(["\t", u, "\n"], ""));
    let gowork = string::join(["go 1.27\n\nuse (\n", string::join(use_lines, ""), ")\n"], "");
    let gowork_path = filepath::join(tmp, "go.work");
    use _ <- result::try(write_text_file(gowork_path, gowork));
    Ok((current_dir, [string::concat("GOWORK=", gowork_path)]))
}

fn run_go_build(build_dir: String, bin_path: String, extra_env: Slice<String>) -> Result<Unit, (Int, String)> {
    match os::mkdirAll(filepath::dir(bin_path), 493) {
        .Some(e) -> Err((1, e.error())),
        .None -> {
            let cmd_opt = exec::command("go", "build", "-o", bin_path, ".");
            match cmd_opt {
                .None -> Err((70, "internal: exec.Command returned nil")),
                .Some(cmd) -> {
                    let mut c = *cmd;
                    c.dir = build_dir;
                    if slice::len(extra_env) > 0 {
                        c.env = slice::concat(os::environ(), extra_env);
                    };
                    let err_buf_opt = bytes::newBufferString("");
                    match err_buf_opt {
                        .Some(eb) -> { c.stderr = Some(eb); },
                        .None -> ()
                    };
                    match (&mut c).run() {
                        .None -> Ok(()),
                        .Some(err) -> {
                            let stderr_text = match err_buf_opt {
                                .Some(eb) -> eb.string(),
                                .None -> err.error()
                            };
                            Err((70, string::concat("internal: generated Go failed to compile (this is a compiler bug, not your program):\n", stderr_text)))
                        }
                    }
                }
            }
        }
    }
}

fn exec_built_binary(bin_path: String, exec_cwd: String, extra_env: Slice<String>, prog_args: Slice<String>) -> (Int, Option<String>) {
    let cmd_opt = exec::command(bin_path);
    match cmd_opt {
        .None -> (70, Some("internal: exec.Command returned nil")),
        .Some(cmd) -> {
            let mut c = *cmd;
            c.args = slice::concat([bin_path], prog_args);
            c.dir = exec_cwd;
            if slice::len(extra_env) > 0 {
                c.env = slice::concat(os::environ(), extra_env);
            };
            match os::stdout { .Some(f) -> { c.stdout = Some(f); }, .None -> () };
            match os::stderr { .Some(f) -> { c.stderr = Some(f); }, .None -> () };
            match os::stdin { .Some(f) -> { c.stdin = Some(f); }, .None -> () };
            match (&mut c).run() {
                .None -> (0, None),
                .Some(err) -> match as<&exec::ExitError>(err) {
                    .Some(ee) -> match ee.processState {
                        .Some(ps) -> (ps.exitCode(), None),
                        .None -> (1, None)
                    },
                    .None -> (1, Some(string::concat("running compiled program: ", err.error())))
                }
            }
        }
    }
}

pub fn build_project_binary(dir: String, out_path: String) -> (Int, ProjectResult, Option<String>) {
    let pr = build_project(dir);
    if project_has_errors(&pr) {
        (1, pr, None)
    } else if pr.entry_module == "" {
        (1, { ..pr, global_errs: slice::append(pr.global_errs, string::concat("no `main` function found in project ", dir)) }, None)
    } else {
        let abs_out = abs_or_raw(out_path);
        match new_scratch("rei0-build-*") {
            .Err(se) -> (1, pr, Some(se)),
            .Ok(tmp) -> {
                let res = if slice::len(pr.dep_projects) > 0 {
                    match prepare_workspace_scratch(tmp, &pr) {
                        .Err(pe) -> Err((1, pe)),
                        .Ok((cur_dir, extra_env)) -> run_go_build(cur_dir, abs_out, extra_env)
                    }
                } else {
                    match materialize_single_project_scratch(tmp, &pr) {
                        .Err(we) -> Err((1, we)),
                        .Ok(bdir) -> run_go_build(bdir, abs_out, ["GOWORK=off"])
                    }
                };
                let _ = os::removeAll(tmp);
                match res {
                    .Ok(_) -> (0, pr, None),
                    .Err((code, msg)) -> (code, pr, Some(msg))
                }
            }
        }
    }
}

fn bin_name() -> String {
    if runtime::gOOS == "windows" { "reiprog.exe" } else { "reiprog" }
}

pub fn run_single(path: String, prog_args: Slice<String>) -> (Int, SingleResult, Option<String>) {
    let res = build_single(path);
    if diag::has_errors(res.diags) {
        (1, res, None)
    } else {
        match new_scratch("rei0-run-*") {
            .Err(se) -> (1, res, Some(se)),
            .Ok(tmp) -> {
                let (cwd, _) = os::getwd();
                let inc_std = uses_std([res.go_src]);
                let prep = {
                    use _ <- result::try(write_text_file(filepath::join(tmp, "main.go"), res.go_src));
                    use _ <- result::try(if inc_std { materialize_std(filepath::join(tmp, ".reistd")) } else { Ok(()) });
                    write_text_file(filepath::join(tmp, "go.mod"), build_scratch_gomod("", inc_std))
                };
                let outcome = match prep {
                    .Err(pe) -> (1, Some(pe)),
                    .Ok(_) -> {
                        let bin_p = filepath::join(tmp, bin_name());
                        match run_go_build(tmp, bin_p, ["GOWORK=off"]) {
                            .Err((code, msg)) -> (code, Some(msg)),
                            .Ok(_) -> exec_built_binary(bin_p, if cwd != "" { cwd } else { tmp }, ["GOWORK=off"], prog_args)
                        }
                    }
                };
                let _ = os::removeAll(tmp);
                (outcome.0, res, outcome.1)
            }
        }
    }
}

pub fn run_project_mode(dir: String, include_tests: Bool, prog_args: Slice<String>) -> (Int, ProjectResult, Option<String>) {
    let pr = if include_tests { build_project_tests(dir) } else { build_project(dir) };
    if project_has_errors(&pr) {
        (1, pr, None)
    } else if pr.entry_module == "" {
        (1, { ..pr, global_errs: slice::append(pr.global_errs, string::concat("no `main` function found in project ", dir)) }, None)
    } else {
        match new_scratch("rei0-run-*") {
            .Err(se) -> (1, pr, Some(se)),
            .Ok(tmp) -> {
                let (cwd, _) = os::getwd();
                let outcome = if slice::len(pr.dep_projects) > 0 {
                    match prepare_workspace_scratch(tmp, &pr) {
                        .Err(pe) -> (1, Some(pe)),
                        .Ok((cur_dir, extra_env)) -> {
                            let bin_p = filepath::join(tmp, bin_name());
                            match run_go_build(cur_dir, bin_p, extra_env) {
                                .Err((code, msg)) -> (code, Some(msg)),
                                .Ok(_) -> exec_built_binary(bin_p, if cwd != "" { cwd } else { cur_dir }, extra_env, prog_args)
                            }
                        }
                    }
                } else {
                    match materialize_single_project_scratch(tmp, &pr) {
                        .Err(pe) -> (1, Some(pe)),
                        .Ok(bdir) -> {
                            let bin_p = filepath::join(tmp, bin_name());
                            match run_go_build(bdir, bin_p, ["GOWORK=off"]) {
                                .Err((code, msg)) -> (code, Some(msg)),
                                .Ok(_) -> exec_built_binary(bin_p, if cwd != "" { cwd } else { bdir }, ["GOWORK=off"], prog_args)
                            }
                        }
                    }
                };
                let _ = os::removeAll(tmp);
                (outcome.0, pr, outcome.1)
            }
        }
    }
}
