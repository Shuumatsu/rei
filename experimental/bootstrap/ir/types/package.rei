import "rei.bootstrap/sexpr"

pub type Type =
    | Con { name: String, args: Slice<Type> }
    | Var(String)
    | Fn { params: Slice<Type>, result: Type }
    | Ref { mut_: Bool, elem: Type }
    | Tuple(Slice<Type>) derive(Eq)

pub fn base(name: String) -> Type {
    .Con { name, args: slice::empty() }
}

pub fn t_int() -> Type { base("Int") }
pub fn t_float() -> Type { base("Float") }
pub fn t_string() -> Type { base("String") }
pub fn t_bool() -> Type { base("Bool") }
pub fn t_byte() -> Type { base("Byte") }
pub fn t_unit() -> Type { base("Unit") }
pub fn t_dynamic() -> Type { base("Dynamic") }

pub fn is_unit(t: Type) -> Bool {
    match t {
        .Con { name, args } -> name == "Unit" && slice::len(args) == 0,
        _ -> false
    }
}

pub fn is_integral(t: Type) -> Bool {
    match t {
        .Con { name, args } -> slice::len(args) == 0 && (
            name == "Int" || name == "Int8" || name == "Int16" || name == "Int32" || name == "Int64" ||
            name == "Uint" || name == "Uint8" || name == "Uint16" || name == "Uint32" || name == "Uint64" ||
            name == "Byte"
        ),
        _ -> false
    }
}

pub fn is_floating(t: Type) -> Bool {
    match t {
        .Con { name, args } -> slice::len(args) == 0 && (name == "Float" || name == "Float32"),
        _ -> false
    }
}

fn all_equal(xs: Slice<Type>, ys: Slice<Type>, idx: Int) -> Bool {
    if idx >= slice::len(xs) {
        true
    } else if !equal(xs[idx], ys[idx]) {
        false
    } else {
        all_equal(xs, ys, idx + 1)
    }
}

pub fn equal(a: Type, b: Type) -> Bool {
    match (a, b) {
        (.Con { name: an, args: aa }, .Con { name: bn, args: ba }) -> an == bn && slice::len(aa) == slice::len(ba) && all_equal(aa, ba, 0),
        (.Var(an), .Var(bn)) -> an == bn,
        (.Fn { params: ap, result: ar }, .Fn { params: bp, result: br }) -> slice::len(ap) == slice::len(bp) && all_equal(ap, bp, 0) && equal(ar, br),
        (.Ref { mut_: am, elem: ae }, .Ref { mut_: bm, elem: be }) -> am == bm && equal(ae, be),
        (.Tuple(as_), .Tuple(bs)) -> slice::len(as_) == slice::len(bs) && all_equal(as_, bs, 0),
        _ -> false
    }
}

pub fn show(t: Type) -> String {
    match t {
        .Con { name, args } -> if slice::len(args) == 0 {
            name
        } else {
            let parts = slice::map(args, |a| show(a));
            string::concat(name, string::concat("<", string::concat(string::join(parts, ", "), ">")))
        },
        .Var(name) -> name,
        .Fn { params, result } -> {
            let parts = slice::map(params, |p| show(p));
            string::concat("fn(", string::concat(string::join(parts, ", "), string::concat(") -> ", show(result))))
        },
        .Ref { mut_, elem } -> if mut_ {
            string::concat("&mut ", show(elem))
        } else {
            string::concat("&", show(elem))
        },
        .Tuple(elems) -> {
            let parts = slice::map(elems, |e| show(e));
            string::concat("(", string::concat(string::join(parts, ", "), ")"))
        }
    }
}

pub fn encode(t: Type) -> sexpr::Sexpr {
    match t {
        .Con { name, args } -> if slice::len(args) == 0 {
            sexpr::atom(name)
        } else {
            let encoded_args = slice::map(args, |a| encode(a));
            sexpr::list(slice::concat([sexpr::atom("con"), sexpr::atom(name)], encoded_args))
        },
        .Fn { params, result } -> {
            let ps = slice::map(params, |p| encode(p));
            sexpr::list([sexpr::atom("fn"), sexpr::list(ps), encode(result)])
        },
        .Tuple(elems) -> {
            let es = slice::map(elems, |e| encode(e));
            sexpr::list(slice::concat([sexpr::atom("tuple")], es))
        },
        .Ref { mut_, elem } -> {
            let m = if mut_ { "mut" } else { "imm" };
            sexpr::list([sexpr::atom("ref"), sexpr::atom(m), encode(elem)])
        },
        .Var(name) -> sexpr::list([sexpr::atom("var"), sexpr::atom(name)])
    }
}

pub fn decode(s: sexpr::Sexpr) -> Result<Type, String> {
    match s {
        .Atom(name) -> Ok(base(name)),
        .List(items) -> {
            use tag <- result::try(sexpr::head(items));
            if tag == "con" {
                use name <- result::try(sexpr::atom_at(items, 1));
                use args <- result::try(sexpr::map_result(items[2..], |it| decode(it)));
                Ok(Type::Con { name, args })
            } else if tag == "fn" {
                use param_items <- result::try(sexpr::list_at(items, 1));
                use params <- result::try(sexpr::map_result(param_items, |it| decode(it)));
                use res_form <- result::try(sexpr::at(items, 2));
                use result <- result::try(decode(res_form));
                Ok(Type::Fn { params, result })
            } else if tag == "tuple" {
                use elems <- result::try(sexpr::map_result(items[1..], |it| decode(it)));
                Ok(Type::Tuple(elems))
            } else if tag == "ref" {
                use m <- result::try(sexpr::atom_at(items, 1));
                use elem_form <- result::try(sexpr::at(items, 2));
                use elem <- result::try(decode(elem_form));
                Ok(Type::Ref { mut_: m == "mut", elem })
            } else if tag == "var" {
                use name <- result::try(sexpr::atom_at(items, 1));
                Ok(Type::Var(name))
            } else {
                Err(string::concat("unknown type form: ", tag))
            }
        }
    }
}
