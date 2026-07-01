// Closures (GRAMMAR.md §7b, §9.4).
//
// `|params| body` is a closure. A leading `|` opens the parameter list; `||` is a
// zero-parameter closure. The body extends as far right as possible (stopping at
// an enclosing delimiter or a separating comma), so `f(|x| a + b, c)` is
// `f((|x| a + b), c)`. A declared return type uses a block body: `|x| -> T { … }`.
//
// Run it:  rei run examples/closures.rei

// A higher-order function that takes a closure (see functions.rei for fn types).
fn map_int(xs: Slice<Int>, f: fn(Int) -> Int) -> Slice<Int> {
    slice::map(xs, f)
}

fn main() -> Unit {
    // In a position where the function type is known (an argument), the parameter
    // types are inferred — write just `|x| …`.
    let squares = map_int([1, 2, 3, 4], |x| x * x);
    debug::printf("squares len={}\n", squares |> slice::len);

    // Bound to a `let` with no expected type, annotate the parameter so its type can
    // be inferred. A closure captures its environment — `factor` is closed over.
    let factor = 10;
    let scale = |x: Int| x * factor;
    debug::printf("scale(5)={}\n", scale(5));

    // A block body with an explicit return type: `|x| -> T { … }`.
    let classify = |n: Int| -> String {
        if n > 0 { "positive" } else { "non-positive" }
    };
    debug::printf("classify(-3)={}\n", classify(-3));

    // A zero-parameter closure with `||`.
    let constant = || 99;
    debug::printf("constant()={}\n", constant());

    // Closures compose with the pipe and the list combinators (see pipes.rei,
    // lists.rei): each `|x| …` is inferred from the combinator's signature.
    let result = [1, 2, 3, 4, 5, 6]
        |> slice::filter(|n| n % 2 == 0)
        |> slice::map(|n| n * 100)
        |> slice::len;
    debug::printf("even-count={}\n", result)
}
