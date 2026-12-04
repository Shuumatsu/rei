import "rei.bootstrap/compiler/syntax/parser"
import "rei.bootstrap/surface"
import "strconv"

pub type Module = {
    name: String,
    ast: surface::Module
}

pub type Library = {
    name: String,
    import_path: String,
    ast: surface::Module
}

pub fn option_source() -> String {
    r#"pub type Option<a> = Some(a) | None

pub fn map(o: Option<a>, f: fn(a) -> b) -> Option<b> {
    match o {
        .Some(x) -> Some(f(x)),
        .None    -> None
    }
}

pub fn then(o: Option<a>, f: fn(a) -> Option<b>) -> Option<b> {
    match o {
        .Some(x) -> f(x),
        .None    -> None
    }
}

pub fn or(o: Option<a>, fallback: a) -> a {
    match o {
        .Some(x) -> x,
        .None    -> fallback
    }
}
"#
}

pub fn result_source() -> String {
    r#"pub type Result<a, e> = Ok(a) | Err(e)

pub fn map(r: Result<a, e>, f: fn(a) -> b) -> Result<b, e> {
    match r {
        .Ok(x)  -> Ok(f(x)),
        .Err(z) -> Err(z)
    }
}

pub fn try(r: Result<a, e>, f: fn(a) -> Result<b, e>) -> Result<b, e> {
    match r {
        .Ok(x)  -> f(x),
        .Err(z) -> Err(z)
    }
}

pub fn map_err(r: Result<a, e>, f: fn(e) -> g) -> Result<a, g> {
    match r {
        .Ok(x)  -> Ok(x),
        .Err(z) -> Err(f(z))
    }
}
"#
}

pub fn list_source() -> String {
    r#"pub type List<a> = Nil | Cons(a, List<a>)

pub fn empty() -> List<a> { List::Nil }

pub fn cons(x: a, xs: List<a>) -> List<a> { List::Cons(x, xs) }

pub fn is_empty(xs: List<a>) -> Bool {
    match xs {
        .Nil        -> true,
        .Cons(_, _) -> false
    }
}

pub fn head(xs: List<a>) -> Option<a> {
    match xs {
        .Nil        -> None,
        .Cons(x, _) -> Some(x)
    }
}

pub fn tail(xs: List<a>) -> Option<List<a>> {
    match xs {
        .Nil        -> None,
        .Cons(_, t) -> Some(t)
    }
}

pub fn len(xs: List<a>) -> Int {
    match xs {
        .Nil        -> 0,
        .Cons(_, t) -> 1 + len(t)
    }
}

pub fn map(xs: List<a>, f: fn(a) -> b) -> List<b> {
    match xs {
        .Nil        -> List::Nil,
        .Cons(x, t) -> List::Cons(f(x), map(t, f))
    }
}

pub fn filter(xs: List<a>, keep: fn(a) -> Bool) -> List<a> {
    match xs {
        .Nil        -> List::Nil,
        .Cons(x, t) -> if keep(x) { List::Cons(x, filter(t, keep)) } else { filter(t, keep) }
    }
}

pub fn foldl(xs: List<a>, init: b, f: fn(b, a) -> b) -> b {
    match xs {
        .Nil        -> init,
        .Cons(x, t) -> foldl(t, f(init, x), f)
    }
}

pub fn foldr(xs: List<a>, init: b, f: fn(a, b) -> b) -> b {
    match xs {
        .Nil        -> init,
        .Cons(x, t) -> f(x, foldr(t, init, f))
    }
}

pub fn reverse(xs: List<a>) -> List<a> {
    foldl(xs, List::Nil, |acc, x| List::Cons(x, acc))
}

pub fn append(xs: List<a>, ys: List<a>) -> List<a> {
    match xs {
        .Nil        -> ys,
        .Cons(x, t) -> List::Cons(x, append(t, ys))
    }
}

pub fn concat(xss: List<List<a>>) -> List<a> {
    foldr(xss, List::Nil, |xs, acc| append(xs, acc))
}

pub fn zip(xs: List<a>, ys: List<b>) -> List<(a, b)> {
    match xs {
        .Nil        -> List::Nil,
        .Cons(x, xt) -> match ys {
            .Nil        -> List::Nil,
            .Cons(y, yt) -> List::Cons((x, y), zip(xt, yt))
        }
    }
}

pub fn find(xs: List<a>, pred: fn(a) -> Bool) -> Option<a> {
    match xs {
        .Nil        -> None,
        .Cons(x, t) -> if pred(x) { Some(x) } else { find(t, pred) }
    }
}

pub fn contains(xs: List<a>, target: a) -> Bool where a: Comparable {
    match xs {
        .Nil        -> false,
        .Cons(x, t) -> if x == target { true } else { contains(t, target) }
    }
}

pub fn take(xs: List<a>, n: Int) -> List<a> {
    if n <= 0 {
        List::Nil
    } else {
        match xs {
            .Nil        -> List::Nil,
            .Cons(x, t) -> List::Cons(x, take(t, n - 1))
        }
    }
}

pub fn drop(xs: List<a>, n: Int) -> List<a> {
    if n <= 0 {
        xs
    } else {
        match xs {
            .Nil        -> List::Nil,
            .Cons(_, t) -> drop(t, n - 1)
        }
    }
}

pub fn from_slice(s: Slice<a>) -> List<a> {
    if slice::len(s) == 0 {
        List::Nil
    } else {
        List::Cons(s[0], from_slice(s[1..]))
    }
}

pub fn to_slice(xs: List<a>) -> Slice<a> {
    match xs {
        .Nil        -> [],
        .Cons(x, t) -> [x, ..to_slice(t)]
    }
}
"#
}

pub fn step_source() -> String {
    r#"pub type Step<s, r> = Continue(s) | Done(r)

pub fn iterate(state: s, f: fn(s) -> Step<s, r>) -> r {
    match f(state) {
        .Continue(next) -> iterate(next, f),
        .Done(result)   -> result
    }
}

pub fn try(r: Result<a, e>, f: fn(a) -> Step<s, Result<b, e>>) -> Step<s, Result<b, e>> {
    match r {
        .Ok(x)  -> f(x),
        .Err(z) -> Step::Done(Err(z))
    }
}

pub fn then(o: Option<a>, f: fn(a) -> Step<s, Option<b>>) -> Step<s, Option<b>> {
    match o {
        .Some(x) -> f(x),
        .None    -> Step::Done(None)
    }
}
"#
}

pub fn goffi_go_source() -> String {
    r#"package goffi

import "rei.dev/std/result"

func ToGo[T any](r result.Result[T, error]) (T, error) {
	if e, ok := r.(result.ResultErr[T, error]); ok {
		var zero T
		return zero, e.F0
	}
	return r.(result.ResultOk[T, error]).F0, nil
}

func Ok[T any](v T) result.Result[T, error]     { return result.ResultOk[T, error]{F0: v} }
func Err[T any](e error) result.Result[T, error] { return result.ResultErr[T, error]{F0: e} }
"#
}

fn make_range(i: Int, n: Int, acc: Slice<Int>) -> Slice<Int> {
    if i >= n { acc } else { make_range(i + 1, n, slice::append(acc, i)) }
}

pub fn tuple_go_source() -> String {
    let arities = make_range(1, 17, slice::empty());
    let lines = slice::map(arities, |n| {
        let idxs = make_range(0, n, slice::empty());
        let tps = slice::map(idxs, |i| string::concat("T", string::concat(strconv::itoa(i), " any")));
        let fs = slice::map(idxs, |i| {
            let s = strconv::itoa(i);
            string::join(["F", s, " T", s], "")
        });
        string::join(["type Tuple", strconv::itoa(n), "[", string::join(tps, ", "), "] struct { ", string::join(fs, "; "), " }\n"], "")
    });
    string::concat("package tuple\n\n", string::join(lines, ""))
}

fn must_parse(name: String, src: String) -> surface::Module {
    let out = parser::parse(src);
    if slice::len(out.diags) > 0 {
        debug::abort(string::concat("stdlib: parse error in ", name))
    } else {
        out.module
    }
}

pub fn modules() -> Slice<Module> {
    [
        Module { name: "option", ast: must_parse("option.rei", option_source()) },
        Module { name: "result", ast: must_parse("result.rei", result_source()) }
    ]
}

pub fn libraries() -> Slice<Library> {
    [
        Library {
            name: "list",
            import_path: "rei.dev/std/list",
            ast: must_parse("list/package.rei", list_source())
        },
        Library {
            name: "step",
            import_path: "rei.dev/std/step",
            ast: must_parse("step/package.rei", step_source())
        }
    ]
}
