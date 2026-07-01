// Destructuring closure parameters (REVIEW.md #2). A `|(a, b)|` param must
// bind a and b in the body; both a bare destructuring closure and one passed to
// list.map must emit defined identifiers.
fn apply2(f: fn((Int, Int)) -> Int, p: (Int, Int)) -> Int {
    f(p)
}

fn main() -> Unit {
    let add: fn((Int, Int)) -> Int = |(a, b)| a + b;
    let pairs = [(1, 2), (3, 4)];
    let sums = slice::map(pairs, |(a, b)| a + b);
    print_int(apply2(add, (10, 20)) + slice::len(sums))
}
