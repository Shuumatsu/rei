import "fmt"
import "os"

fn assert_true(cond: Bool, msg: String) -> Unit {
    if !cond {
        let _ = fmt::println(string::concat("FAIL: ", msg));
        os::exit(1);
    };
}

fn main() -> Unit {
    let mut loader = package::new_loader();
    match package::load(&mut loader, "strconv", "") {
        .Err(e) -> debug::abort(string::concat("failed to load strconv: ", e)),
        .Ok(pkg) -> {
            assert_true(pkg.name == "strconv", "strconv pkg name");
            match package::lookup_func(&pkg, "atoi") {
                .None -> debug::abort("missing strconv.atoi"),
                .Some(sig) -> {
                    assert_true(sig.go_name == "Atoi", "Atoi go_name");
                    assert_true(sig.opaque == "", "Atoi not opaque");
                    assert_true(slice::len(sig.params) == 1, "Atoi 1 param");
                }
            };
        }
    };
    match package::load(&mut loader, "go/types", "") {
        .Err(e) -> debug::abort(string::concat("failed to load go/types: ", e)),
        .Ok(pkg) -> {
            assert_true(pkg.name == "types", "go/types pkg name");
            match package::lookup_value(&pkg, "universe") {
                .None -> debug::abort("missing types.Universe"),
                .Some(vs) -> assert_true(vs.go_name == "Universe", "Universe go_name")
            };
            let ft_opt = slice::filter(pkg.types, |p| p.0 == "types.Object");
            assert_true(slice::len(ft_opt) == 1, "types.Object surfaced");
            assert_true(ft_opt[0].1.is_interface, "types.Object is_interface");
            match package::lookup_method(&ft_opt[0].1, "exported") {
                .None -> debug::abort("missing Object.Exported"),
                .Some(msig) -> assert_true(msig.go_name == "Exported", "Exported go_name")
            };
            let tn_opt = slice::filter(pkg.types, |p| p.0 == "types.TypeName");
            assert_true(slice::len(tn_opt) == 1, "types.TypeName surfaced");
            match package::lookup_method(&tn_opt[0].1, "type_") {
                .None -> debug::abort("missing TypeName.Type (as type_)"),
                .Some(msig) -> assert_true(msig.go_name == "Type", "Type go_name")
            };
        }
    };
}
