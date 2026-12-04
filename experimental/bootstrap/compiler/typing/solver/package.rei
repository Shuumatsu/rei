import "rei.bootstrap/types"
import "strconv"

pub type Type =
    | Con { name: String, args: Slice<Type> }
    | Var { id: Int, name: String }
    | Meta(Int)
    | Fn { params: Slice<Type>, result: Type }
    | Ref { mut_: Bool, elem: Type }
    | Tuple(Slice<Type>)

pub type Scheme = {
    vars: Slice<(Int, String)>,
    bounds: Slice<(Int, Slice<Type>)>,
    ty: Type
}

pub type Solver = {
    cells: Slice<Option<Type>>,
    next_var: Int
}

pub fn new_solver() -> Solver {
    Solver { cells: slice::empty(), next_var: 1 }
}

pub fn fresh_meta(s: &mut Solver) -> Type {
    let id = slice::len(s.cells);
    s.cells = slice::append(s.cells, None);
    Type::Meta(id)
}

pub fn fresh_var(s: &mut Solver, name: String) -> (Int, Type) {
    let id = s.next_var;
    s.next_var = id + 1;
    (id, Type::Var { id, name })
}

pub fn base(name: String) -> Type {
    Type::Con { name, args: slice::empty() }
}

pub fn t_int() -> Type { base("Int") }
pub fn t_int8() -> Type { base("Int8") }
pub fn t_int16() -> Type { base("Int16") }
pub fn t_int32() -> Type { base("Int32") }
pub fn t_int64() -> Type { base("Int64") }
pub fn t_uint() -> Type { base("Uint") }
pub fn t_uint8() -> Type { base("Uint8") }
pub fn t_uint16() -> Type { base("Uint16") }
pub fn t_uint32() -> Type { base("Uint32") }
pub fn t_uint64() -> Type { base("Uint64") }
pub fn t_float() -> Type { base("Float") }
pub fn t_float32() -> Type { base("Float32") }
pub fn t_string() -> Type { base("String") }
pub fn t_bool() -> Type { base("Bool") }
pub fn t_byte() -> Type { base("Byte") }
pub fn t_unit() -> Type { base("Unit") }
pub fn t_dynamic() -> Type { base("Dynamic") }

pub fn is_base_name(name: String) -> Bool {
    name == "Int" || name == "Int8" || name == "Int16" || name == "Int32" || name == "Int64" ||
    name == "Uint" || name == "Uint8" || name == "Uint16" || name == "Uint32" || name == "Uint64" ||
    name == "Float" || name == "Float32" ||
    name == "String" || name == "Bool" || name == "Byte" || name == "Unit" || name == "Dynamic"
}

pub fn lookup_base(name: String) -> Option<Type> {
    if is_base_name(name) { Some(base(name)) } else { None }
}

pub fn monotype(ty: Type) -> Scheme {
    Scheme { vars: slice::empty(), bounds: slice::empty(), ty }
}

pub fn force(s: &Solver, t: Type) -> Type {
    match t {
        .Meta(id) -> if id >= 0 && id < slice::len(s.cells) {
            match s.cells[id] {
                .Some(next) -> force(s, next),
                .None -> t
            }
        } else {
            t
        },
        _ -> t
    }
}

pub fn is_unit(s: &Solver, t: Type) -> Bool {
    match force(s, t) {
        .Con { name, args } -> name == "Unit" && slice::len(args) == 0,
        _ -> false
    }
}

pub fn is_integral(s: &Solver, t: Type) -> Bool {
    match force(s, t) {
        .Con { name, args } -> slice::len(args) == 0 && (
            name == "Int" || name == "Int8" || name == "Int16" || name == "Int32" || name == "Int64" ||
            name == "Uint" || name == "Uint8" || name == "Uint16" || name == "Uint32" || name == "Uint64" ||
            name == "Byte"
        ),
        _ -> false
    }
}

pub fn is_floating(s: &Solver, t: Type) -> Bool {
    match force(s, t) {
        .Con { name, args } -> slice::len(args) == 0 && (name == "Float" || name == "Float32"),
        _ -> false
    }
}

pub fn show(s: &Solver, t: Type) -> String {
    match force(s, t) {
        .Con { name, args } -> if slice::len(args) == 0 {
            name
        } else {
            let parts = slice::map(args, |a| show(s, a));
            string::join([name, "<", string::join(parts, ", "), ">"], "")
        },
        .Var { id, name } -> name,
        .Meta(id) -> string::concat("?", strconv::itoa(id)),
        .Fn { params, result } -> {
            let parts = slice::map(params, |p| show(s, p));
            string::join(["fn(", string::join(parts, ", "), ") -> ", show(s, result)], "")
        },
        .Ref { mut_, elem } -> if mut_ {
            string::concat("&mut ", show(s, elem))
        } else {
            string::concat("&", show(s, elem))
        },
        .Tuple(elems) -> {
            let parts = slice::map(elems, |e| show(s, e));
            string::join(["(", string::join(parts, ", "), ")"], "")
        }
    }
}

fn occurs(s: &Solver, target_id: Int, t: Type) -> Bool {
    match force(s, t) {
        .Meta(id) -> id == target_id,
        .Con { name, args } -> slice::len(slice::filter(args, |a| occurs(s, target_id, a))) > 0,
        .Fn { params, result } -> slice::len(slice::filter(params, |p| occurs(s, target_id, p))) > 0 || occurs(s, target_id, result),
        .Ref { mut_, elem } -> occurs(s, target_id, elem),
        .Tuple(elems) -> slice::len(slice::filter(elems, |e| occurs(s, target_id, e))) > 0,
        .Var { id, name } -> false
    }
}

fn bind_meta(s: &mut Solver, id: Int, t: Type) -> Result<Unit, String> {
    if occurs(s, id, t) {
        Err(string::join(["infinite type: ?", strconv::itoa(id), " occurs in ", show(s, t)], ""))
    } else {
        s.cells[id] = Some(t);
        Ok(())
    }
}

fn unify_slices(s: &mut Solver, xs: Slice<Type>, ys: Slice<Type>, idx: Int) -> Result<Unit, String> {
    if idx >= slice::len(xs) {
        Ok(())
    } else {
        use _ <- result::try(unify(s, xs[idx], ys[idx]));
        unify_slices(s, xs, ys, idx + 1)
    }
}

fn mismatch(s: &Solver, a: Type, b: Type) -> Result<Unit, String> {
    Err(string::join(["type mismatch: expected ", show(s, a), ", found ", show(s, b)], ""))
}

pub fn unify(s: &mut Solver, raw_a: Type, raw_b: Type) -> Result<Unit, String> {
    let a = force(s, raw_a);
    let b = force(s, raw_b);
    if equal(s, a, b) {
        Ok(())
    } else {
        match a {
            .Meta(id) -> bind_meta(s, id, b),
            _ -> match b {
                .Meta(id) -> bind_meta(s, id, a),
                _ -> match (a, b) {
                    (.Con { name: na, args: aa }, .Con { name: nb, args: ab }) ->
                        if na == nb && slice::len(aa) == slice::len(ab) {
                            unify_slices(s, aa, ab, 0)
                        } else {
                            mismatch(s, a, b)
                        },
                    (.Fn { params: pa, result: ra }, .Fn { params: pb, result: rb }) ->
                        if slice::len(pa) == slice::len(pb) {
                            use _ <- result::try(unify_slices(s, pa, pb, 0));
                            unify(s, ra, rb)
                        } else {
                            mismatch(s, a, b)
                        },
                    (.Ref { mut_: ma, elem: ea }, .Ref { mut_: mb, elem: eb }) ->
                        if ma == mb {
                            unify(s, ea, eb)
                        } else {
                            mismatch(s, a, b)
                        },
                    (.Tuple(ea), .Tuple(eb)) ->
                        if slice::len(ea) == slice::len(eb) {
                            unify_slices(s, ea, eb, 0)
                        } else {
                            mismatch(s, a, b)
                        },
                    (.Var { id: ia, name: _ }, .Var { id: ib, name: _ }) ->
                        if ia == ib { Ok(()) } else { mismatch(s, a, b) },
                    _ -> mismatch(s, a, b)
                }
            }
        }
    }
}

pub fn trial(s: &mut Solver, f: fn(&mut Solver) -> Bool) -> Bool {
    let saved_cells = slice::concat(s.cells, slice::empty());
    let saved_var = s.next_var;
    if f(s) {
        true
    } else {
        s.cells = saved_cells;
        s.next_var = saved_var;
        false
    }
}

fn equal_slices(s: &Solver, xs: Slice<Type>, ys: Slice<Type>, idx: Int) -> Bool {
    if idx >= slice::len(xs) {
        true
    } else {
        equal(s, xs[idx], ys[idx]) && equal_slices(s, xs, ys, idx + 1)
    }
}

pub fn equal(s: &Solver, raw_a: Type, raw_b: Type) -> Bool {
    let a = force(s, raw_a);
    let b = force(s, raw_b);
    match (a, b) {
        (.Con { name: na, args: aa }, .Con { name: nb, args: ab }) ->
            na == nb && slice::len(aa) == slice::len(ab) && equal_slices(s, aa, ab, 0),
        (.Var { id: ia, name: _ }, .Var { id: ib, name: _ }) -> ia == ib,
        (.Meta(ia), .Meta(ib)) -> ia == ib,
        (.Fn { params: pa, result: ra }, .Fn { params: pb, result: rb }) ->
            slice::len(pa) == slice::len(pb) && equal_slices(s, pa, pb, 0) && equal(s, ra, rb),
        (.Ref { mut_: ma, elem: ea }, .Ref { mut_: mb, elem: eb }) ->
            ma == mb && equal(s, ea, eb),
        (.Tuple(ea), .Tuple(eb)) ->
            slice::len(ea) == slice::len(eb) && equal_slices(s, ea, eb, 0),
        _ -> false
    }
}

fn lookup_subst(sub: Slice<(Int, Type)>, id: Int) -> Option<Type> {
    let found = slice::filter(sub, |p| p.0 == id);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn substitute(s: &Solver, t: Type, sub: Slice<(Int, Type)>) -> Type {
    match force(s, t) {
        .Var { id, name } -> option::or(lookup_subst(sub, id), t),
        .Meta(_) -> force(s, t),
        .Con { name, args } -> if slice::len(args) == 0 {
            Type::Con { name, args }
        } else {
            Type::Con { name, args: slice::map(args, |a| substitute(s, a, sub)) }
        },
        .Fn { params, result } -> Type::Fn {
            params: slice::map(params, |p| substitute(s, p, sub)),
            result: substitute(s, result, sub)
        },
        .Ref { mut_, elem } -> Type::Ref { mut_, elem: substitute(s, elem, sub) },
        .Tuple(elems) -> Type::Tuple(slice::map(elems, |e| substitute(s, e, sub)))
    }
}

pub fn map_type(s: &Solver, t: Type, f: fn(Type) -> Type) -> Type {
    match force(s, t) {
        .Con { name, args } -> if slice::len(args) == 0 {
            f(Type::Con { name, args })
        } else {
            f(Type::Con { name, args: slice::map(args, |a| map_type(s, a, f)) })
        },
        .Fn { params, result } -> f(Type::Fn {
            params: slice::map(params, |p| map_type(s, p, f)),
            result: map_type(s, result, f)
        }),
        .Ref { mut_, elem } -> f(Type::Ref { mut_, elem: map_type(s, elem, f) }),
        .Tuple(elems) -> f(Type::Tuple(slice::map(elems, |e| map_type(s, e, f)))),
        other -> f(other)
    }
}

pub fn solved_all(s: &Solver, ts: Slice<Type>) -> Option<Slice<types::Type>> {
    slice::fold(ts, Some(slice::empty()), |acc, t| {
        use prev <- option::then(acc);
        use st <- option::then(solved(s, t));
        Some(slice::append(prev, st))
    })
}

pub fn solved(s: &Solver, t: Type) -> Option<types::Type> {
    match force(s, t) {
        .Con { name, args } -> if slice::len(args) == 0 {
            Some(types::base(name))
        } else {
            use sargs <- option::then(solved_all(s, args));
            Some(types::Type::Con { name, args: sargs })
        },
        .Var { id, name } -> Some(types::Type::Var(name)),
        .Fn { params, result } -> {
            use sparams <- option::then(solved_all(s, params));
            use sres <- option::then(solved(s, result));
            Some(types::Type::Fn { params: sparams, result: sres })
        },
        .Ref { mut_, elem } -> {
            use selem <- option::then(solved(s, elem));
            Some(types::Type::Ref { mut_, elem: selem })
        },
        .Tuple(elems) -> {
            use selems <- option::then(solved_all(s, elems));
            Some(types::Type::Tuple(selems))
        },
        .Meta(_) -> None
    }
}
