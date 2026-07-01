// Nested *literal* sub-patterns inside a constructor pattern: `.Ok(true)` and
// `.Ok(false)` match a bool literal carried by the Result variant — distinct from
// a nullary-variant sub-pattern — so each routes through the if-chain emitter.
fn classify(r: Result<Bool, String>) -> Int {
    match r {
        .Ok(true) -> 1,
        .Ok(false) -> 2,
        .Err(_) -> 3
    }
}

fn main() -> Unit {
    print_int(classify(Ok(true)) + classify(Ok(false)) + classify(Err("no")))
}
