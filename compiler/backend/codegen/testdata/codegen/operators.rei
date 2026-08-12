// Operators route through the capability system: `<` requires Ord (-> cmp.Ordered),
// `==` requires Comparable (-> comparable), and fixed-width numerics lower to their
// native Go operators (REVIEW.md #3, #4).

fn less(x: a, y: a) -> Bool where a: Ord {
    x < y
}

fn eq(x: a, y: a) -> Bool where a: Comparable {
    x == y
}

fn add8(x: Int8, y: Int8) -> Int8 {
    x + y
}

fn mulf(x: Float32, y: Float32) -> Float32 {
    x * y
}

fn band(x: Byte, y: Byte) -> Byte {
    x & y
}

fn main() -> Unit {
    let _ = add8(1, 2);
    let _ = mulf(1.0, 2.0);
    let _ = band(1, 2);
    let _ = less(1, 2);
    let _ = eq(1, 2);
    print_int(0)
}
