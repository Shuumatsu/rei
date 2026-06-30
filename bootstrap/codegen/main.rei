// main.rei — the test runner / demo entry point for the rei-authored code
// generator. `rei run bootstrap/codegen` compiles the whole package to Go,
// builds it, and runs this `main`, which executes the rei unit suite.

import "fmt"

fn demo_file() -> goast::GoFile {
    let circle = goast::ty_name("ShapeCircle")
    let switch_stmt = goast::GoStmt::GoTypeSwitch("v", goast::id("s"), [
        goast::GoCase {
            types: [circle],
            body: [goast::ret(goast::binary("*", goast::sel(goast::id("v"), "F0"), goast::sel(goast::id("v"), "F0")))],
        },
        goast::GoCase {
            types: ([] : Slice<goast::GoType>),
            body: [goast::expr_stmt(goast::call(goast::id("panic"), [goast::lit("\"unreachable\"")]))],
        },
    ])
    goast::GoFile {
        pkg: "demo",
        imports: ([] : Slice<String>),
        decls: [
            goast::GoDecl::GoInterfaceDecl {
                name: "Shape",
                type_params: ([] : Slice<goast::GoTypeParam>),
                embeds: ([] : Slice<goast::GoType>),
                methods: [goast::method_sig("isShape", ([] : Slice<goast::GoType>), None)],
            },
            goast::GoDecl::GoStructDecl {
                name: "ShapeCircle",
                type_params: ([] : Slice<goast::GoTypeParam>),
                fields: [goast::field("F0", goast::ty_name("float64"))],
            },
            goast::GoDecl::GoFuncDecl {
                name: "area",
                type_params: ([] : Slice<goast::GoTypeParam>),
                params: [goast::param("s", goast::ty_name("Shape"))],
                result: goast::ty_name("float64"),
                body: [switch_stmt],
            },
        ],
    }
}

fn main() -> Unit {
    let _ = fmt::println(print::render_file(demo_file()))
    ()
}
