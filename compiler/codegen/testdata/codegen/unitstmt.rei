// Bare unit-typed expression statements: a standalone `()` and an if/else whose
// branches are `()` must lower to valid Go statements, not dangling expressions.
fn main() -> Unit {
    ();
    if true { () } else { () };
    print_int(42)
}
