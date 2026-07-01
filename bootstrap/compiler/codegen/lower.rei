// lower.rei — the code generator: rei core IR → Go AST (go/ast), via the goast
// builders. This is the heart of the module, the analogue of the Go `codegen`
// package. Every function is a total, structural map from a core node to a
// go/ast node; the interesting cases are result-placement (a rei block/if/match
// is an expression, a Go one is a statement — DYNAMICS.md §4) and `match` on an
// ADT lowering to a Go type-switch (DYNAMICS.md §3).
import "rei.bootstrap/compiler/core" as core
import "rei.bootstrap/compiler/types" as types
import "go/ast"
import "go/token"
import "strings"
import "strconv"

// Dest is where an expression's value must be placed: returned, or assigned to a
// named Go variable. It threads through the statement-producing lowering so a
// block/if/match tail lands in the right spot without a second pass.
pub type Dest = DReturn | DAssign(String)

fn place(dest: Dest, e: ast::Expr) -> ast::Stmt {
    match dest {
        .DReturn -> goast::ret([e]),
        .DAssign(name) -> goast::assign(goast::name_expr(name), e)
    }
}

// --- types (DYNAMICS.md §2) --------------------------------------------------

pub fn lower_type(t: types::Type) -> ast::Expr {
    match t {
        .Con { name, args } -> lower_con_type(name, args),
        .Var(name) -> goast::name_expr(name),
        .Ref { mutable, elem } -> goast::star(lower_type(elem)),
        .Fn { params, result } -> goast::name_expr("any"),   // function types: erased for now
        .Tuple(elems) -> goast::name_expr("any"),            // tuples: TupleN deferred
        .Meta(id) -> goast::name_expr("any")                 // unsolved meta (should not reach codegen)
    }
}

fn lower_con_type(name: String, args: Slice<types::Type>) -> ast::Expr {
    if name == "Int" {
        goast::name_expr("int")
    } else if name == "Float" {
        goast::name_expr("float64")
    } else if name == "String" {
        goast::name_expr("string")
    } else if name == "Bool" {
        goast::name_expr("bool")
    } else if name == "Byte" {
        goast::name_expr("byte")
    } else if name == "Unit" {
        goast::ty_unit()
    } else if name == "Slice" {
        goast::ty_slice(lower_type(args[0]))
    } else if name == "Map" {
        goast::ty_map(lower_type(args[0]), lower_type(args[1]))
    } else {
        goast::name_expr(name)
    }
}

// --- literals & operators ---------------------------------------------------

fn lower_lit(kind: core::LitKind, lit: String) -> ast::Expr {
    match kind {
        .IntLit -> goast::int_lit(lit),
        .FloatLit -> goast::float_lit(lit),
        .StringLit -> goast::string_lit(strconv::quote(lit)),
        .BoolLit -> goast::name_expr(lit),
        .ByteLit -> goast::int_lit(lit),
        .UnitLit -> goast::composite(goast::ty_unit(), ([] : Slice<ast::Expr>))
    }
}

fn lower_binop(op: core::BinOp) -> token::Token {
    match op {
        .Add -> token::aDD,
        .Sub -> token::sUB,
        .Mul -> token::mUL,
        .Div -> token::qUO,
        .Rem -> token::rEM,
        .Eq -> token::eQL,
        .Ne -> token::nEQ,
        .Lt -> token::lSS,
        .Gt -> token::gTR,
        .Le -> token::lEQ,
        .Ge -> token::gEQ,
        .BitAnd -> token::aND,
        .BitOr -> token::oR,
        .BitXor -> token::xOR,
        .Shl -> token::sHL,
        .Shr -> token::sHR,
        .And -> token::lAND,
        .Or -> token::lOR
    }
}

fn lower_unary(op: core::UnOp, x: core::Expr) -> ast::Expr {
    match op {
        .Neg -> goast::unary(token::sUB, lower_expr(x)),
        .Not -> goast::unary(token::nOT, lower_expr(x)),
        .Deref -> goast::star(lower_expr(x)),
        .Ref -> goast::unary(token::aND, lower_expr(x))
    }
}

// --- expressions (DYNAMICS.md §4) -------------------------------------------

// lower_expr maps a core expression that has a direct Go-expression form. A
// block/if/match in expression position is wrapped in an immediately-invoked
// func literal (result-placement into `return`).
pub fn lower_expr(e: core::Expr) -> ast::Expr {
    match e.kind {
        .Lit { kind, lit } -> lower_lit(kind, lit),
        .Var(sym) -> goast::name_expr(sym.name),
        .Binary { op, left, right } -> goast::binary(lower_binop(op), lower_expr(left), lower_expr(right)),
        .Unary { op, x } -> lower_unary(op, x),
        .App { callee, args } -> goast::call(lower_expr(callee), lower_exprs(args)),
        .FieldExpr { recv, name } -> goast::sel(lower_expr(recv), name),
        .Index { recv, index: idx } -> goast::index(lower_expr(recv), lower_expr(idx)),
        .Con { con, args } -> goast::composite(goast::name_expr(variant_name(con)), lower_exprs(args)),
        .Record { fields } -> lower_record(e.ty, fields),
        .Match { scrutinee, arms } -> iife(e.ty, lower_expr_to(e, .DReturn)),
        .If { cond, then_, else_ } -> iife(e.ty, lower_expr_to(e, .DReturn)),
        .BlockExpr(b) -> iife(e.ty, lower_block_to(b, .DReturn)),
        _ -> goast::name_expr("nil")
    }
}

fn lower_exprs(es: Slice<core::Expr>) -> Slice<ast::Expr> {
    slice::map(es, |e| lower_expr(e))
}

// iife wraps result-placing statements in `func() T { … }()`.
fn iife(ty: types::Type, body: Slice<ast::Stmt>) -> ast::Expr {
    goast::call(goast::func_lit(lower_type(ty), body), ([] : Slice<ast::Expr>))
}

fn lower_record(ty: types::Type, fields: Slice<core::FieldInit>) -> ast::Expr {
    let kvs = slice::map(fields, |f| goast::kv(f.name, lower_expr(f.value)));
    goast::composite_kv(lower_type(ty), kvs)
}

// variant_name is the Go struct name of a constructor: `ShapeCircle` (DYNAMICS §3).
fn variant_name(con: core::ConRef) -> String {
    strings::join([con.ty, con.variant], "")
}

// --- statements & result-placement ------------------------------------------

// lower_expr_to emits the Go statements that place `e`'s value into `dest`. A
// direct expression is a single place statement; a match/if/block recurses so its
// every tail lands in `dest`.
pub fn lower_expr_to(e: core::Expr, dest: Dest) -> Slice<ast::Stmt> {
    match e.kind {
        .Match { scrutinee, arms } -> [lower_match(scrutinee, arms, dest)],
        .If { cond, then_, else_ } -> [lower_if(cond, then_, else_, dest)],
        .BlockExpr(b) -> lower_block_to(b, dest),
        _ -> [place(dest, lower_expr(e))]
    }
}

fn lower_if(cond: core::Expr, then_: core::Expr, else_: core::Expr, dest: Dest) -> ast::Stmt {
    let then_block = goast::block(lower_expr_to(then_, dest));
    let else_block = goast::block(lower_expr_to(else_, dest));
    goast::if_else(lower_expr(cond), then_block, else_block)
}

// lower_match lowers a `match` on an ADT scrutinee to a Go type-switch
// (DYNAMICS.md §3–§4): each constructor arm becomes a `case VariantStruct:` that
// binds the variant's fields and places its body into `dest`.
fn lower_match(scrutinee: core::Expr, arms: Slice<core::MatchArm>, dest: Dest) -> ast::Stmt {
    let cases = slice::map(arms, |arm| lower_arm(arm, dest));
    // An exhaustive match (no wildcard) gets a `default: panic(...)` so the emitted
    // Go type-switch satisfies Go's control-flow analysis; the arm is proven
    // unreachable by rei's exhaustiveness check (DYNAMICS.md §4, §8).
    let all = if has_default_arm(arms) { cases } else { util::cat(cases, [panic_default()]) };
    goast::type_switch("__s", lower_expr(scrutinee), all)
}

fn has_default_arm(arms: Slice<core::MatchArm>) -> Bool {
    slice::len(slice::filter(arms, |a| is_default_arm(a))) > 0
}
fn is_default_arm(a: core::MatchArm) -> Bool {
    match a.pat.kind {
        .WildcardPat -> true,
        .BindPat(name) -> true,
        _ -> false
    }
}
fn panic_default() -> ast::Stmt {
    let msg = goast::string_lit("\"unreachable: non-exhaustive match\"");
    goast::default_case([goast::expr_stmt(goast::call(goast::name_expr("panic"), [msg]))])
}

fn lower_arm(arm: core::MatchArm, dest: Dest) -> ast::Stmt {
    match arm.pat.kind {
        .ConPat { con, args } -> {
            let binds = con_field_binds(args);
            let body = util::cat(binds, lower_expr_to(arm.body, dest));
            goast::type_case([goast::name_expr(variant_name(con))], body)
        },
        .WildcardPat -> goast::default_case(lower_expr_to(arm.body, dest)),
        .BindPat(name) -> goast::default_case(lower_expr_to(arm.body, dest)),
        _ -> goast::default_case(lower_expr_to(arm.body, dest))
    }
}

// con_field_binds binds a constructor pattern's positional sub-patterns to the
// switch value's fields: `name := __s.F0`, … (only simple binders for now).
fn con_field_binds(args: Slice<core::Pattern>) -> Slice<ast::Stmt> {
    con_field_binds_from(args, 0)
}
fn con_field_binds_from(args: Slice<core::Pattern>, i: Int) -> Slice<ast::Stmt> {
    match args {
        [] -> ([] : Slice<ast::Stmt>),
        [head, ..tail] -> {
            let rest = con_field_binds_from(tail, i + 1);
            match head.kind {
                .BindPat(name) -> [goast::define([goast::name_expr(name)], goast::sel(goast::name_expr("__s"), field_name(i))), ..rest],
                _ -> rest
            }
        },
        _ -> ([] : Slice<ast::Stmt>)
    }
}

fn field_name(i: Int) -> String {
    strings::join(["F", strconv::itoa(i)], "")
}

fn lower_stmt(s: core::Stmt) -> ast::Stmt {
    match s {
        .LetStmt { pat, init } -> match pat.kind {
            .BindPat(name) -> goast::define([goast::name_expr(name)], lower_expr(init)),
            _ -> goast::expr_stmt(lower_expr(init))
        },
        .AssignStmt { lvalue, value } -> goast::assign(lower_expr(lvalue), lower_expr(value)),
        .ExprStmt(e) -> goast::expr_stmt(lower_expr(e))
    }
}

pub fn lower_block_to(b: core::Block, dest: Dest) -> Slice<ast::Stmt> {
    lower_stmts(b.stmts, dest)
}

// lower_stmts lowers a statement list; the final ExprStmt is the block's result
// and is placed into `dest`, the rest are plain statements.
fn lower_stmts(stmts: Slice<core::Stmt>, dest: Dest) -> Slice<ast::Stmt> {
    match stmts {
        [] -> ([] : Slice<ast::Stmt>),
        [last] -> match last {
            .ExprStmt(e) -> lower_expr_to(e, dest),
            _ -> [lower_stmt(last)]
        },
        [head, ..tail] -> [lower_stmt(head), ..lower_stmts(tail, dest)],
        _ -> ([] : Slice<ast::Stmt>)
    }
}

// --- declarations (DYNAMICS.md §3) ------------------------------------------

pub fn lower_decl(d: core::Decl) -> Slice<ast::Decl> {
    match d {
        .FnDecl { is_pub, name, type_params, params, result, body } -> [lower_fn(name, params, result, body)],
        .TypeDecl { is_pub, name, type_params, body, derives } -> lower_type_decl(name, body),
        .InterfaceDecl { is_pub, name } -> ([] : Slice<ast::Decl>),    // interfaces deferred
        .ImplDecl { ty } -> ([] : Slice<ast::Decl>)                   // impl methods deferred
    }
}

fn lower_fn(name: String, params: Slice<core::Param>, result: types::Type, body: core::Block) -> ast::Decl {
    let go_params = goast::field_list(slice::map(params, |p| goast::named_field(p.name, lower_type(p.ty))));
    let go_results = goast::field_list([goast::field_of(lower_type(result))]);
    let go_body = goast::block(lower_block_to(body, .DReturn));
    goast::func_decl(name, go_params, go_results, go_body)
}

// lower_type_decl lowers a record to a struct and an ADT to a sealed interface
// plus one struct per variant with an `isD()` marker (DYNAMICS.md §3).
fn lower_type_decl(name: String, body: core::TypeBody) -> Slice<ast::Decl> {
    match body {
        .RecordBody(fields) -> [goast::struct_decl(name, slice::map(fields, |f| goast::named_field(f.name, lower_type(f.ty))))],
        .SumBody(variants) -> lower_adt(name, variants),
        .AliasBody(t) -> ([] : Slice<ast::Decl>)   // nominal alias: deferred
    }
}

fn lower_adt(name: String, variants: Slice<core::Variant>) -> Slice<ast::Decl> {
    let marker = marker_name(name);
    let iface = goast::iface_decl(name, [marker]);
    let variant_decls = util::flat_map(variants, |v| lower_variant(name, marker, v));
    [iface, ..variant_decls]
}

fn lower_variant(adt: String, marker: String, v: core::Variant) -> Slice<ast::Decl> {
    let struct_name = strings::join([adt, v.name], "");
    let go_fields = lower_variant_fields(v.fields, 0);
    let struct_ = goast::struct_decl(struct_name, go_fields);
    let method = goast::marker_method(struct_name, marker);
    [struct_, method]
}

// A variant's positional fields are named F0, F1, … (DYNAMICS.md §3).
fn lower_variant_fields(fields: Slice<core::Field>, i: Int) -> Slice<Option<&ast::Field>> {
    match fields {
        [] -> ([] : Slice<Option<&ast::Field>>),
        [head, ..tail] -> [goast::named_field(field_name(i), lower_type(head.ty)), ..lower_variant_fields(tail, i + 1)],
        _ -> ([] : Slice<Option<&ast::Field>>)
    }
}

fn marker_name(adt: String) -> String {
    strings::join(["is", adt], "")
}

// --- module -----------------------------------------------------------------

pub fn lower_module(pkg: String, m: core::Module) -> &ast::File {
    let decls = util::flat_map(m.decls, |d| lower_decl(d));
    goast::file(pkg, decls)
}
