// Option, Result, and `use` (SYNTAX.md §10; TYPING.md §7; ELABORATION.md, CODEGEN.md §5).
//
// `Option<a>` models a value that may be absent (`Some`/`None`); `Result<a, e>`
// models success or failure (`Ok`/`Err`). Their constructors are available
// unqualified. The prelude `option`/`result` modules provide combinators, and the
// `use` statement is a monadic flattener: `use x <- result.try(r)` binds `x` on
// the `Ok` path and short-circuits to an early `Err` otherwise. These types are
// authored in rei (see stdlib/), not built into the compiler.
//
// Run it:  rei run examples/option_result.rei

// Option: return None for the absent case instead of a sentinel or nil.
fn safe_div(a: Int, b: Int) -> Option<Int> {
    if b == 0 { None } else { Some(a / b) }
}

// Result: carry an error value on failure. A custom error type is an ordinary
// ADT; deriving Show lets it render in diagnostics. (A sum needs two variants or a
// payload — a bare `type E = OneCase` would be read as a type alias.)
type MathError = DivByZero | Overflow derive(Show)

fn checked_div(a: Int, b: Int) -> Result<Int, MathError> {
    if b == 0 { Err(MathError::DivByZero) } else { Ok(a / b) }
}

// `use` chains Result-returning steps. Each `use x <- result.try(step)` either
// binds `x` (on Ok) or returns early with the Err — no explicit match needed. A
// `use` must have a continuation, so it can never be a block's last statement.
fn sum_of_quotients(a: Int, b: Int, c: Int) -> Result<Int, MathError> {
    use x <- result::try(checked_div(a, b));
    use y <- result::try(checked_div(a, c));
    Ok(x + y)
}

fn main() -> Unit {
    // Option combinators: `map` transforms a present value; `or` supplies a default.
    let doubled = safe_div(84, 2) |> option::map(|n| n * 2);
    debug::printf("doubled={}\n", option::or(doubled, -1)); // 84
    debug::printf("div-by-zero or default={}\n", option::or(safe_div(1, 0), -1)); // -1

    // Match to inspect an Option directly.
    match safe_div(10, 3) {
        .Some(q) -> debug::printf("10/3 = {}\n", q),
        .None -> debug::printf("undefined\n")
    };

    // `use`-based propagation: the happy path returns Ok; any failing step returns
    // its Err early.
    match sum_of_quotients(12, 3, 4) {
        .Ok(total) -> debug::printf("sum_of_quotients ok={}\n", total), // 4 + 3 = 7
        .Err(_) -> debug::printf("sum_of_quotients failed\n")
    };
    match sum_of_quotients(12, 0, 4) {
        .Ok(total) -> debug::printf("ok={}\n", total),
        .Err(e) -> debug::printf("failed with {}\n", e) // short-circuited on the first step
    };

    // `result.map` transforms the Ok value (leaving an Err untouched); `map_err`
    // transforms the Err value. Both keep the other side intact.
    let scaled = checked_div(20, 5) |> result::map(|n| n * 10);
    match scaled {
        .Ok(v) -> debug::printf("scaled={}\n", v), // 40
        .Err(_) -> debug::printf("err\n")
    }
}
