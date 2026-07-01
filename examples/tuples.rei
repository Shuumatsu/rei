// Tuples (GRAMMAR.md §9.2, §9.4, §9.5).
//
// A tuple is a fixed-size, heterogeneous, anonymous product. `(a, b)` is a pair;
// `(a, b, c)` a triple; a 1-tuple is written `(x,)` with a trailing comma (plain
// `(x)` is just grouping). Tuples are destructured with patterns and projected by
// position with `.0`, `.1`, ….
//
// Run it:  rei run examples/tuples.rei

// Tuples are first-class: they appear in signatures as `(T1, T2, …)`.
fn divmod(a: Int, b: Int) -> (Int, Int) {
    (a / b, a % b)
}

// Destructure a tuple parameter with a tuple pattern.
fn manhattan(p: (Int, Int)) -> Int {
    let (x, y) = p;
    abs(x) + abs(y)
}

fn abs(n: Int) -> Int {
    if n < 0 { -n } else { n }
}

fn main() -> Unit {
    // Construction and positional projection with `.0` / `.1` / `.2`.
    let triple = (10, 20, 30);
    debug::printf("triple .0={} .2={}\n", triple.0, triple.2);

    // Destructuring `let`: bind every element at once. `_` ignores a position.
    let (q, r) = divmod(17, 5);
    debug::printf("17 / 5 = {} rem {}\n", q, r);
    let (_, middle, _) = triple;
    debug::printf("middle={}\n", middle);

    // A 1-tuple needs the trailing comma to distinguish it from grouping.
    let single = (42,);
    let (only,) = single;
    debug::printf("single={}\n", only);

    // Tuples nest and hold mixed types.
    let mixed = ("origin", (0, 0));
    let (name, (cx, cy)) = mixed;
    debug::printf("{} at ({},{})\n", name, cx, cy);

    debug::printf("manhattan(-3,4)={}\n", manhattan((-3, 4)))
}
