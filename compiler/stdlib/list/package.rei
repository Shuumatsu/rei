// The `list` library: a functional cons list, written entirely in rei with NO
// compiler knowledge of it (not a builtin, not a prelude module, no bare
// constructors). Import it explicitly:
//
//     import "rei.dev/std/list"
//     let xs = list::from_slice([1, 2, 3])
//     let ys = list::map(xs, |n| n + 1)
//
// Unlike the slice-backed `Slice` builtin (Go `[]T`, O(1) index/len), a `List` is
// a singly-linked cons structure: O(1) prepend (`cons`) and head/tail, O(n) index.
// Use `Slice` for random access and Go interop; use `List` for functional,
// prepend-and-recurse code. `from_slice`/`to_slice` bridge the two.
pub type List<a> = Nil | Cons(a, List<a>)

// empty is the empty list (`Nil`).
pub fn empty() -> List<a> { List::Nil }

// cons prepends x — O(1), sharing the existing tail.
pub fn cons(x: a, xs: List<a>) -> List<a> { List::Cons(x, xs) }

pub fn is_empty(xs: List<a>) -> Bool {
    match xs {
        .Nil        -> true,
        .Cons(_, _) -> false
    }
}

// head returns the first element, or None for the empty list.
pub fn head(xs: List<a>) -> Option<a> {
    match xs {
        .Nil        -> None,
        .Cons(x, _) -> Some(x)
    }
}

// tail returns the list without its first element, or None for the empty list.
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

// foldl is the tail-recursive left fold: foldl([a,b,c], z, f) = f(f(f(z,a),b),c).
pub fn foldl(xs: List<a>, init: b, f: fn(b, a) -> b) -> b {
    match xs {
        .Nil        -> init,
        .Cons(x, t) -> foldl(t, f(init, x), f)
    }
}

// foldr is the right fold: foldr([a,b,c], z, f) = f(a, f(b, f(c, z))).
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

// from_slice builds a List from a Slice (the Go-backed builtin), preserving order.
pub fn from_slice(s: Slice<a>) -> List<a> {
    if slice::len(s) == 0 {
        List::Nil
    } else {
        List::Cons(s[0], from_slice(s[1..]))
    }
}

// to_slice collects a List into a Slice, preserving order.
pub fn to_slice(xs: List<a>) -> Slice<a> {
    match xs {
        .Nil        -> [],
        .Cons(x, t) -> [x, ..to_slice(t)]
    }
}
