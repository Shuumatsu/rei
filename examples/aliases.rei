// Type aliases — `using Name = T` (GRAMMAR.md §9.1).
//
// `using Name = T` makes `Name` a *synonym* for `T` — the two are fully
// interchangeable, with no conversion. This contrasts with `type Name = …`,
// which introduces a brand-new *nominal* type. An alias just gives a structural
// type an intention-revealing name.
//
// Run it:  rei run examples/aliases.rei

using Celsius = Int
using Scores = Slice<Int>

// An alias may be *parameterized*: `Pair<a>` is interchangeable with `(a, a)`, and
// an application `Pair<Int>` resolves to `(Int, Int)`. (Contrast `using` with a
// `type X = T` declaration, which makes `X` a fresh *nominal* type — distinct from
// `T`, with no implicit conversion either way.)
using Pair<a> = (a, a)

// A Celsius is an Int, so Int operations apply and Int values flow in directly —
// no `where` bound and no wrapping/unwrapping.
fn warmer(a: Celsius, b: Celsius) -> Celsius {
    if a > b { a } else { b }
}

// Scores is just Slice<Int>, so the list combinators work on it unchanged.
fn how_many(s: Scores) -> Int {
    s |> slice::len
}

// Pair<Int> is literally (Int, Int): a tuple flows in, tuple patterns destructure.
fn swap(p: Pair<Int>) -> Pair<Int> {
    let (a, b) = p;
    (b, a)
}

fn main() -> Unit {
    let t: Celsius = 20;            // an Int literal is accepted as a Celsius
    print_int(warmer(t, 25));       // 25 — a Celsius flows where an Int is expected
    print_int(how_many([90, 80]));  // 2  — a Slice<Int> literal is accepted as Scores
    let (x, y) = swap((1, 2));      // a Pair<Int> is just a tuple
    print_int(x * 10 + y)          // 21
}
