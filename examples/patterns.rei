// Pattern matching (GRAMMAR.md §9.5; STATICS.md §9).
//
// Patterns appear in `match` arms, `let`, closure parameters, and `use`. This file
// is the full pattern language: wildcards, literals, bindings, constructor and
// record patterns, tuples, or-patterns, as-patterns, guards, and `if let`. `match`
// is checked for exhaustiveness — a missing case is a compile error.
//
// Run it:  rei run examples/patterns.rei

type Json =
    | Null
    | Bool(Bool)
    | Num(Int)
    | Arr { items: Slice<Json> }

fn main() -> Unit {
    // Literal patterns + a required wildcard (Int is an infinite domain). The
    // wildcard `_` binds nothing.
    let n = 7;
    let parity = match n {
        0 -> "zero",
        _ -> "nonzero"
    };
    debug::printf("parity={}\n", parity);

    // Or-patterns: `p1 | p2 | p3` matches any alternative (the branches must bind
    // the same names — here, none).
    let small = match n {
        1 | 2 | 3 -> true,
        _ -> false
    };
    debug::printf("small={}\n", small);

    // Guards: `pattern if condition ->` matches only when the guard holds. A guarded
    // arm never counts toward exhaustiveness, so a catch-all is still needed.
    let sign = match n {
        x if x > 0 -> "positive",
        x if x < 0 -> "negative",
        _ -> "zero"
    };
    debug::printf("sign={}\n", sign);

    // Constructor patterns over an ADT, positional and record-form, plus a nested
    // pattern (matching inside the `Arr`'s element list). Exhaustive over Json.
    let describe = |j: Json| -> String {
        match j {
            .Null -> "null",
            .Bool(b) -> if b { "true" } else { "false" },
            .Num(v) -> if v == 0 { "zero-num" } else { "num" },
            .Arr { items } -> if (items |> slice::len) == 0 { "empty-arr" } else { "arr" }
        }
    };
    debug::printf("{} {} {}\n",
        describe(Json::Null), describe(Json::Num(0)), describe(Json::Arr { items: [Json::Null] }));

    // As-patterns: `name @ pattern` binds the whole value while also matching its
    // shape. Here `whole` is the entire tuple, and `a`/`b` its parts.
    let pair = (3, 4);
    let summary = match pair {
        whole @ (a, b) if a < b -> {
            let (lo, hi) = whole;
            hi - lo
        },
        _ -> 0
    };
    debug::printf("summary={}\n", summary);

    // Destructuring `let`: a tuple pattern and a record pattern bind several names at
    // once. Record-punning `{ width, height }` binds each field to its own name.
    let (x, y) = (1, 2);
    debug::printf("x={} y={}\n", x, y);

    // `if let` matches a single pattern, running the `then` branch when it fits and
    // the `else` otherwise — sugar for a two-arm `match`.
    let maybe = Json::Num(42);
    if let .Num(v) = maybe {
        debug::printf("got num {}\n", v)
    } else {
        debug::printf("not a num\n")
    }
}
