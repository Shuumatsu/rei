// Tuple-match per-arm scoping (REVIEW.md #1). Each arm destructures the same
// tuple; an arm binding `a`/`b` that shadows the outer `a` must stay confined.
fn classify(t: (Int, Int), a: Int) -> Int {
    match t {
        (0, b) -> b + a,
        (a, 0) -> a,
        (a, b) -> a + b
    }
}

fn main() -> Unit {
    print_int(classify((0, 7), 100) + classify((3, 0), 100) + classify((2, 4), 100))
}
