fn divmod(a: Int, b: Int) -> (Int, Int) {
    (a / b, a % b)
}

fn main() -> Unit {
    let t = divmod(17, 5);
    let (q, r) = t;
    print_int(q * 100 + r + t.0)
}
