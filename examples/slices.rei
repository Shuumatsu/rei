// Slices (GRAMMAR.md §9.4, §9.5; DYNAMICS.md §2 — `Slice<T>` is a Go slice).
//
// A `Slice<T>` is the built-in ordered, homogeneous sequence: a Go `[]T`, with
// O(1) indexing and length. Literals use `[…]`, with an optional spread tail
// `[head, ..rest]`. Elements are read by index `xs[i]`, and sub-slices by range
// `xs[lo..hi]`. The prelude `slice` module provides `map`, `filter`, and `len`.
// (For a functional cons list with O(1) prepend, import `rei.dev/std/list`.)
//
// Run it:  rei run examples/slices.rei

// Recurse over a slice with patterns: `[head, ..tail]` peels the first element and
// binds the rest. A slice scrutinee always needs a catch-all because its length is
// unbounded (the open Slice domain), so the wildcard `_` here stands for the empty
// slice, ending the recursion.
fn sum(xs: Slice<Int>) -> Int {
    match xs {
        [head, ..tail] -> head + sum(tail),
        _ -> 0
    }
}

// Slice patterns match by shape: `[]` (empty), `[_]` (exactly one), `[_, _]`
// (exactly two), and `[head, ..tail]` (one or more, binding the rest). Distinct
// shapes coexist in one `match`; a wildcard is still required because a slice's
// length is unbounded (the wildcard here genuinely covers slices of three or more).
fn describe(xs: Slice<Int>) -> String {
    match xs {
        [] -> "empty",
        [_] -> "one",
        [_, _] -> "two",
        _ -> "many"
    }
}

// A `&mut` slice view aliases the parent's backing array, so writing through it is
// visible to the caller (Go slice semantics; the `&mut` is erased at codegen).
fn double_first(s: &mut Slice<Int>) -> Unit {
    s[0] = s[0] * 2;
}

fn main() -> Unit {
    // A slice literal. Indexing is `xs[i]` (0-based).
    let xs = [10, 20, 30, 40];
    debug::printf("xs[0]={} xs[3]={} len={}\n", xs[0], xs[3], xs |> slice::len);

    // Spread tail: build a new slice with elements prepended to an existing one.
    let more = [1, 2, ..xs];
    debug::printf("more len={} more[2]={}\n", more |> slice::len, more[2]);

    // Range slicing (Rust-style, half-open): `xs[lo..hi]`, inclusive `xs[lo..=hi]`,
    // and open-ended `xs[lo..]` / `xs[..hi]` / `xs[..]`. A sub-slice is an O(1) view.
    let mid = xs[1..3];
    debug::printf("mid={} {} tail_from_2={}\n", mid[0], mid[1], slice::len(xs[2..]));

    // A mutable sub-slice view: mutating it mutates `xs`'s backing array.
    let mut ys = [5, 6, 7];
    double_first(&mut ys[0..2]);
    debug::printf("ys[0] after double_first = {}\n", ys[0]);

    // `slice.map` transforms each element; `slice.filter` keeps those passing a test.
    let evens_squared = xs
        |> slice::filter(|n| n % 2 == 0)
        |> slice::map(|n| n * n);
    debug::printf("evens_squared len={}\n", evens_squared |> slice::len);

    // Slices can hold any element type — including tuples and records.
    let pairs = [(1, "one"), (2, "two"), (3, "three")];
    let (num, word) = pairs[1];
    debug::printf("pairs[1] = {} {}\n", num, word);

    // Recursive fold over the whole slice, and shape classification.
    debug::printf("sum={} describe([7])={} describe(xs)={}\n",
        sum(xs), describe([7]), describe(xs))
}
