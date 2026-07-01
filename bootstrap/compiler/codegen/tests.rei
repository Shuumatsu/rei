// tests.rei — rei unit tests for the code generator, run by main. Each test
// builds a core::Module, compiles it, and asserts on the emitted Go (substring
// checks, robust to gofmt spacing). run_all returns "" on success, else the first
// failure message.
import "rei.bootstrap/compiler/core" as core
import "rei.bootstrap/compiler/types" as types
import "strings"

// --- tiny builders for sample core IR ---------------------------------------

fn t_con(name: String) -> types::Type { .Con { name, args: ([] : Slice<types::Type>) } }
fn field(name: String, ty: types::Type) -> core::Field { core::Field { name, ty } }
fn param(name: String, ty: types::Type) -> core::Param { core::Param { name, ty } }
fn e(ty: types::Type, kind: core::ExprKind) -> core::Expr { core::Expr { ty, kind } }
fn lit_int(v: String) -> core::Expr { e(t_con("Int"), .Lit { kind: .IntLit, lit: v }) }
fn var_(name: String, ty: types::Type) -> core::Expr {
    e(ty, .Var(core::Symbol { module: None, name, kind: .SymLocal }))
}
fn pat(ty: types::Type, kind: core::PatternKind) -> core::Pattern { core::Pattern { ty, kind } }
fn conref(ty: String, variant: String) -> core::ConRef { core::ConRef { module: None, ty, variant } }
fn estmt(x: core::Expr) -> core::Stmt { .ExprStmt(x) }
fn body_of(x: core::Expr) -> core::Block { core::Block { stmts: [estmt(x)] } }

// --- assertions -------------------------------------------------------------

fn ok(cond: Bool, msg: String) -> String { if cond { "" } else { msg } }
fn first_fail(a: String, b: String) -> String { if a != "" { a } else { b } }
fn has(got: String, needle: String, label: String) -> String {
    ok(strings::contains(got, needle), strings::join([label, " — missing `", needle, "` in:\n", got], ""))
}

// --- sample: a Shape ADT + a `describe` function that matches on it ----------

pub fn sample_shapes() -> core::Module {
    let shape = core::Decl::TypeDecl {
        is_pub: true,
        name: "Shape",
        type_params: ([] : Slice<core::TypeParam>),
        derives: ([] : Slice<String>),
        body: .SumBody([
            core::Variant { name: "Circle", is_record: false, fields: [field("f0", t_con("Float"))] },
            core::Variant { name: "Rect", is_record: false, fields: [field("f0", t_con("Float")), field("f1", t_con("Float"))] },
        ]),
    };
    let arms = [
        core::MatchArm {
            pat: pat(t_con("Shape"), .ConPat { con: conref("Shape", "Circle"), args: [pat(t_con("Float"), .BindPat("r"))] }),
            guard: None,
            body: var_("r", t_con("Float")),
        },
        core::MatchArm {
            pat: pat(t_con("Shape"), .ConPat { con: conref("Shape", "Rect"), args: [pat(t_con("Float"), .BindPat("w")), pat(t_con("Float"), .BindPat("h"))] }),
            guard: None,
            body: e(t_con("Float"), .Binary { op: .Mul, left: var_("w", t_con("Float")), right: var_("h", t_con("Float")) }),
        },
    ];
    let area = core::Decl::FnDecl {
        is_pub: true,
        name: "area",
        type_params: ([] : Slice<core::TypeParam>),
        params: [param("s", t_con("Shape"))],
        result: t_con("Float"),
        body: body_of(e(t_con("Float"), .Match { scrutinee: var_("s", t_con("Shape")), arms })),
    };
    core::Module { imports: ([] : Slice<core::Import>), decls: [shape, area] }
}

// --- sample: a record + a function with a binary expression ------------------

fn sample_point() -> core::Module {
    let point = core::Decl::TypeDecl {
        is_pub: true,
        name: "Point",
        type_params: ([] : Slice<core::TypeParam>),
        derives: ([] : Slice<String>),
        body: .RecordBody([field("x", t_con("Int")), field("y", t_con("Int"))]),
    };
    let add = core::Decl::FnDecl {
        is_pub: true,
        name: "add",
        type_params: ([] : Slice<core::TypeParam>),
        params: [param("a", t_con("Int")), param("b", t_con("Int"))],
        result: t_con("Int"),
        body: body_of(e(t_con("Int"), .Binary { op: .Add, left: var_("a", t_con("Int")), right: var_("b", t_con("Int")) })),
    };
    core::Module { imports: ([] : Slice<core::Import>), decls: [point, add] }
}

// --- tests ------------------------------------------------------------------

fn test_adt_to_sealed_interface() -> String {
    let got = codegen::compile("shapes", sample_shapes());
    let c1 = has(got, "type Shape interface", "ADT → interface");
    let c2 = first_fail(c1, has(got, "isShape()", "sealing marker"));
    let c3 = first_fail(c2, has(got, "type ShapeCircle struct", "variant struct"));
    let c4 = first_fail(c3, has(got, "func (ShapeRect) isShape()", "variant marker method"));
    first_fail(c4, has(got, "F1 float64", "positional field F1"))
}

fn test_match_to_type_switch() -> String {
    let got = codegen::compile("shapes", sample_shapes());
    let c1 = has(got, "switch __s := s.(type)", "match → type-switch");
    let c2 = first_fail(c1, has(got, "case ShapeCircle:", "type-switch case"));
    let c3 = first_fail(c2, has(got, "r := __s.F0", "field binding"));
    first_fail(c3, has(got, "w * h", "arm body"))
}

fn test_record_and_binary() -> String {
    let got = codegen::compile("m", sample_point());
    let c1 = has(got, "type Point struct", "record → struct");
    let c2 = first_fail(c1, has(got, "x int", "record field"));
    let c3 = first_fail(c2, has(got, "func add(a int, b int)", "function signature"));
    first_fail(c3, has(got, "return a + b", "binary expression"))
}

pub fn run_all() -> String {
    let a = test_adt_to_sealed_interface();
    let b = first_fail(a, test_match_to_type_switch());
    first_fail(b, test_record_and_binary())
}
