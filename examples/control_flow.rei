// Control flow as expressions (GRAMMAR.md §9.4, STATICS.md §7).
//
// rei v1 has no statement-level loops or early `return` (those keywords are
// reserved). Control flow is `if`, `match`, and blocks — all *expressions* that
// yield a value. Iteration over data is done with recursion (see tree.rei) and
// the list combinators (see lists.rei).
//
// Run it:  rei run examples/control_flow.rei

// `if`/`else` is an expression: both branches produce the same type and the value
// flows out. There is no ternary operator — `if` is it.
fn abs(n: Int) -> Int {
    if n < 0 { -n } else { n }
}

// `else if` chains. The whole chain is one expression; the last `else` makes it
// total (every Int maps to a grade).
fn grade(score: Int) -> String {
    if score >= 90 {
        "A"
    } else if score >= 80 {
        "B"
    } else if score >= 70 {
        "C"
    } else {
        "F"
    }
}

// `match` as an expression on a value scrutinee. For Int (an infinite domain) a
// wildcard arm is required; see patterns.rei for the full pattern language.
fn http_text(code: Int) -> String {
    match code {
        200 -> "OK",
        404 -> "Not Found",
        500 -> "Server Error",
        _ -> "Unknown"
    }
}

fn main() -> Unit {
    debug::printf("abs(-8)={} grade(85)={}\n", abs(-8), grade(85));
    debug::printf("http 404={} http 200={}\n", http_text(404), http_text(200));

    // `if` and `match` are values, so they compose directly inside expressions.
    let tag = if abs(-3) == 3 { "ok" } else { "bug" };
    debug::printf("tag={}\n", tag);

    // A `match` on Bool is exhaustive with both `true` and `false` (no wildcard).
    let flag = true;
    let word = match flag {
        true -> "yes",
        false -> "no"
    };
    debug::printf("word={}\n", word)
}
