// The pipe operator `|>` (GRAMMAR.md §7c, §8; DYNAMICS.md §1).
//
// `x |> f` is `f(x)`, and `x |> f(a, …)` is `f(x, a, …)` — the left value becomes
// the FIRST argument. `|>` is left-associative and binds looser than every other
// operator, so `x + 1 |> f` is `(x + 1) |> f` and `x |> f |> g` is `g(f(x))`. A
// pipeline is a single expression, so it may span lines freely (each stage on its
// own line) — the statement runs until its `;`, the idiomatic way to write
// data-transformation chains.
//
// Run it:  rei run examples/pipes.rei

fn double(n: Int) -> Int {
    n * 2
}

fn add(n: Int, k: Int) -> Int {
    n + k
}

fn main() -> Unit {
    // `x |> f` feeds x as f's first argument. Chains read left-to-right.
    let a = 5 |> double;           // double(5) = 10
    debug::printf("a={}\n", a);

    // `x |> f(args)` inserts x before the written arguments: add(10, 3).
    let b = 10 |> add(3);          // add(10, 3) = 13
    debug::printf("b={}\n", b);

    // `|>` binds loosest, so the whole left side is computed first, then piped.
    let c = 3 + 4 |> double;       // double(3 + 4) = 14
    debug::printf("c={}\n", c);

    // Left-associative chaining: g(f(x)).
    let d = 5 |> double |> add(100);   // add(double(5), 100) = 110
    debug::printf("d={}\n", d);

    // The common use: a multi-line data pipeline. A leading `|>` continues the
    // previous line, so each stage gets its own line (see lists.rei, closures.rei).
    let result = [1, 2, 3, 4, 5, 6, 7, 8]
        |> slice::filter(|n| n % 2 == 0)
        |> slice::map(|n| n * n)
        |> slice::len;
    debug::printf("pipeline result={}\n", result)
}
