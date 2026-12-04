import "rei.bootstrap/compiler/backend/codegen"
import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/base/source"
import "rei.bootstrap/compiler/driver"
import "rei.bootstrap/compiler/syntax/lexer"
import "rei.bootstrap/compiler/syntax/parser"
import "rei.bootstrap/compiler/syntax/token"
import "rei.bootstrap/core"
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "fmt"
import "os"
import "strconv"

fn eprint(msg: String) -> Unit {
    match os::stderr {
        .Some(f) -> { let _ = fmt::fprint(f, msg); },
        .None -> ()
    }
}

fn eprintln(msg: String) -> Unit {
    match os::stderr {
        .Some(f) -> { let _ = fmt::fprintln(f, msg); },
        .None -> ()
    }
}

fn read_text(path: String) -> String {
    let (bs, err) = os::readFile(path);
    match err {
        .Some(e) -> {
            eprintln(string::concat("rei0: ", e.error()));
            os::exit(1);
            ""
        },
        .None -> string::from_bytes(bs)
    }
}

fn exit_or(code: Int, def: Int) -> Int {
    if code != 0 { code } else { def }
}

fn cmd_lex(path: String) -> Unit {
    if driver::is_dir(path) {
        eprintln(string::join(["rei0 lex: ", path, " is a directory; lex operates on a single .rei file"], ""));
        os::exit(2);
    };
    let src = read_text(path);
    let file = source::new_file(path, src);
    let out = lexer::tokenize(src);
    let _ = slice::fold(out.tokens, (), |_, t| {
        if t.kind != token::Kind::Eof {
            let (line, col) = source::position(file, t.pos);
            let loc = string::join([strconv::itoa(line), ":", strconv::itoa(col)], "");
            let _ = fmt::printf("%-8s %s\n", loc, token::token_str(t));
        };
    });
    if slice::len(out.diags) > 0 {
        eprint(diag::render_all(file, out.diags));
    };
    if diag::has_errors(out.diags) {
        os::exit(1);
    };
}

fn cmd_parse(path: String) -> Unit {
    if driver::is_dir(path) {
        eprintln(string::join(["rei0 parse: ", path, " is a directory; parse operates on a single .rei file"], ""));
        os::exit(2);
    };
    let src = read_text(path);
    let file = source::new_file(path, src);
    let out = parser::parse(src);
    let _ = fmt::print(surface::print_module(out.module));
    if slice::len(out.diags) > 0 {
        eprint(diag::render_all(file, out.diags));
    };
    if diag::has_errors(out.diags) {
        os::exit(1);
    };
}

fn cmd_check(path: String) -> Unit {
    if driver::is_dir(path) {
        let pr = driver::build_project(path);
        eprint(driver::render_project_diagnostics(&pr));
        if driver::project_has_errors(&pr) {
            os::exit(1);
        };
    } else {
        let res = driver::check_single(path);
        eprint(driver::render_single_diagnostics(&res));
        if diag::has_errors(res.diags) {
            os::exit(1);
        };
    }
}

fn cmd_core(path: String) -> Unit {
    if driver::is_dir(path) {
        let pr = driver::build_project(path);
        eprint(driver::render_project_diagnostics(&pr));
        if driver::project_has_errors(&pr) {
            os::exit(1);
        };
        let _ = slice::fold(pr.modules, (), |_, m| {
            let _ = fmt::print(core::emit(m.core_mod));
        });
    } else {
        let res = driver::build_single(path);
        eprint(driver::render_single_diagnostics(&res));
        if diag::has_errors(res.diags) {
            os::exit(1);
        };
        match res.core_mod {
            .Some(cm) -> { let _ = fmt::print(core::emit(cm)); },
            .None -> ()
        };
    }
}

fn cmd_build(args: Slice<String>) -> Unit {
    let (out_bin, target) = if slice::len(args) == 1 {
        ("", args[0])
    } else if slice::len(args) == 3 && (args[0] == "-o" || args[0] == "--output") {
        (args[1], args[2])
    } else if slice::len(args) == 3 && (args[1] == "-o" || args[1] == "--output") {
        (args[2], args[0])
    } else {
        eprintln("usage: rei0 build [-o <bin>] <target>");
        os::exit(2);
        ("", "")
    };
    if driver::is_dir(target) {
        if out_bin != "" {
            let (code, pr, berr) = driver::build_project_binary(target, out_bin);
            eprint(driver::render_project_diagnostics(&pr));
            match berr {
                .Some(msg) -> {
                    eprintln(msg);
                    os::exit(exit_or(code, 1));
                },
                .None -> if code != 0 {
                    os::exit(code);
                }
            };
        } else {
            let pr = driver::build_project(target);
            eprint(driver::render_project_diagnostics(&pr));
            if driver::project_has_errors(&pr) {
                os::exit(1);
            };
            let _ = slice::fold(pr.modules, (), |_, m| {
                let _ = fmt::printf("// === %s ===\n%s", m.go_path, m.go_src);
                if m.drei != "" {
                    let _ = fmt::printf("// === %s.d.rei ===\n%s", m.name, m.drei);
                };
            });
        }
    } else {
        let res = driver::build_single(target);
        eprint(driver::render_single_diagnostics(&res));
        if diag::has_errors(res.diags) {
            os::exit(1);
        };
        let _ = fmt::print(res.go_src);
    }
}

fn cmd_run(args: Slice<String>) -> Unit {
    if slice::len(args) < 1 {
        eprintln("usage: rei0 run <target> [args...]");
        os::exit(2);
    };
    let target = args[0];
    let prog_args = args[1..];
    if driver::is_dir(target) {
        let (code, pr, rerr) = driver::run_project_mode(target, false, prog_args);
        eprint(driver::render_project_diagnostics(&pr));
        match rerr {
            .Some(msg) -> {
                eprintln(msg);
                os::exit(exit_or(code, 1));
            },
            .None -> if code != 0 {
                os::exit(code);
            }
        };
    } else {
        let (code, res, rerr) = driver::run_single(target, prog_args);
        eprint(driver::render_single_diagnostics(&res));
        match rerr {
            .Some(msg) -> {
                eprintln(msg);
                os::exit(exit_or(code, 1));
            },
            .None -> if code != 0 {
                os::exit(code);
            }
        };
    }
}

fn cmd_test(path: String) -> Unit {
    if !driver::is_dir(path) {
        eprintln(string::join(["rei0 test: ", path, " is not a directory; test operates on a package directory"], ""));
        os::exit(2);
    };
    let (code, pr, rerr) = driver::run_project_mode(path, true, slice::empty());
    eprint(driver::render_project_diagnostics(&pr));
    match rerr {
        .Some(msg) -> {
            eprintln(msg);
            os::exit(exit_or(code, 1));
        },
        .None -> if code != 0 {
            os::exit(code);
        }
    };
}

fn cmd_drei(path: String) -> Unit {
    if driver::is_dir(path) {
        let pr = driver::build_project(path);
        eprint(driver::render_project_diagnostics(&pr));
        if driver::project_has_errors(&pr) {
            os::exit(1);
        };
        let _ = slice::fold(pr.modules, (), |_, m| {
            let _ = fmt::print(m.drei);
        });
    } else {
        let text = read_text(path);
        match iface::load(text) {
            .Err(msg) -> {
                eprintln(string::concat("rei0 drei: ", msg));
                os::exit(1);
            },
            .Ok(m) -> {
                let _ = fmt::print(iface::emit(m));
            }
        }
    }
}

fn cmd_core_lint(path: String) -> Unit {
    let text = read_text(path);
    match core::load(text) {
        .Err(msg) -> {
            eprintln(string::concat("rei0 core-lint: ", msg));
            os::exit(1);
        },
        .Ok(m) -> {
            let errs = core::lint(m);
            if slice::len(errs) > 0 {
                let _ = slice::fold(errs, (), |_, e| {
                    eprintln(string::concat("core lint error: ", e));
                });
                os::exit(1);
            };
            let _ = fmt::print(core::emit(m));
        }
    }
}

fn default_pkg_name(m: core::Module) -> String {
    let mains = slice::filter(m.decls, |d| match d.kind {
        .FnDecl { export: _, name, type_params: _, params: _, result: _, body: _ } -> name == "main",
        _ -> false
    });
    if slice::len(mains) > 0 { "main" } else { "reiout" }
}

fn cmd_codegen(path: String, pkg_override: String) -> Unit {
    let text = read_text(path);
    match core::load(text) {
        .Err(msg) -> {
            eprintln(string::concat("rei0 codegen: ", msg));
            os::exit(1);
        },
        .Ok(m) -> {
            let errs = core::lint(m);
            if slice::len(errs) > 0 {
                let _ = slice::fold(errs, (), |_, e| {
                    eprintln(string::concat("core lint error: ", e));
                });
                os::exit(1);
            };
            let pkg = if pkg_override != "" { pkg_override } else { default_pkg_name(m) };
            let _ = fmt::print(codegen::translate(m, pkg));
        }
    }
}

fn usage() -> Unit {
    eprintln("usage: rei0 <lex|parse|check|core|build|run|test|drei|core-lint|codegen> <args...>");
    os::exit(2);
}

fn main() -> Unit {
    let args = os::args;
    let n = slice::len(args);
    if n < 3 {
        usage();
    } else {
        let sub = args[1];
        let rest = args[2..];
        if sub == "lex" && slice::len(rest) == 1 {
            cmd_lex(rest[0])
        } else if sub == "parse" && slice::len(rest) == 1 {
            cmd_parse(rest[0])
        } else if sub == "check" && slice::len(rest) == 1 {
            cmd_check(rest[0])
        } else if sub == "core" && slice::len(rest) == 1 {
            cmd_core(rest[0])
        } else if sub == "build" {
            cmd_build(rest)
        } else if sub == "run" {
            cmd_run(rest)
        } else if sub == "test" && slice::len(rest) == 1 {
            cmd_test(rest[0])
        } else if sub == "drei" && slice::len(rest) == 1 {
            cmd_drei(rest[0])
        } else if sub == "core-lint" && slice::len(rest) == 1 {
            cmd_core_lint(rest[0])
        } else if sub == "codegen" && (slice::len(rest) == 1 || slice::len(rest) == 2) {
            let pkg = if slice::len(rest) == 2 { rest[1] } else { "" };
            cmd_codegen(rest[0], pkg)
        } else {
            usage()
        }
    }
}
