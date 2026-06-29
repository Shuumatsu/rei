// Lists (GRAMMAR.md §9.4, §9.5; DYNAMICS.md §2 — `List<T>` is a Go slice).
//
// A `List<T>` is an ordered, homogeneous sequence. Literals use `[…]`, with an
// optional spread tail `[head, ..rest]`. Elements are read by index `xs[i]`. The
// prelude `list` module provides `map`, `filter`, and `len`; richer iteration is
// done by recursion over a list pattern (see the `sum` function below).
//
// Run it:  rei run examples/lists.rei

// Recurse over a list with patterns: `[head, ..tail]` peels the first element and
// binds the rest. A list scrutinee always needs a catch-all because its length is
// unbounded (the open List domain), so the wildcard `_` here stands for the empty
// list, ending the recursion.
fn sum(xs: List<Int>) -> Int {
    match xs {
        [head, ..tail] -> head + sum(tail)
        _ -> 0
    }
}

// List patterns match by shape: `[]` (empty), `[_]` (exactly one), `[_, _]`
// (exactly two), and `[head, ..tail]` (one or more, binding the rest). Distinct
// shapes coexist in one `match`; a wildcard is still required because a list's
// length is unbounded (the wildcard here genuinely covers lists of three or more).
fn describe(xs: List<Int>) -> String {
    match xs {
        [] -> "empty"
        [_] -> "one"
        [_, _] -> "two"
        _ -> "many"
    }
}

fn main() -> Unit {
    // A list literal. Indexing is `xs[i]` (0-based).
    let xs = [10, 20, 30, 40]
    debug::printf("xs[0]={} xs[3]={} len={}\n", xs[0], xs[3], xs |> list::len)

    // Spread tail: build a new list with elements prepended to an existing one.
    let more = [1, 2, ..xs]
    debug::printf("more len={} more[2]={}\n", more |> list::len, more[2])

    // `list.map` transforms each element; `list.filter` keeps those passing a test.
    // (Closures are inferred here from the combinator type — see closures.rei.)
    let evens_squared = xs
        |> list::filter(|n| n % 2 == 0)
        |> list::map(|n| n * n)
    debug::printf("evens_squared len={}\n", evens_squared |> list::len)

    // Lists can hold any element type — including tuples and records.
    let pairs = [(1, "one"), (2, "two"), (3, "three")]
    let (num, word) = pairs[1]
    debug::printf("pairs[1] = {} {}\n", num, word)

    // Recursive fold over the whole list, and shape classification.
    debug::printf("sum={} describe([7])={} describe(xs)={}\n",
        sum(xs), describe([7]), describe(xs))
}
