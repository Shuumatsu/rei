// 1-element tuples: `(x,)` literal, `(T,)` type, `(x,)` pattern, and `.0` projection.
fn first(t: (Int,)) -> Int {
    let (x,) = t;
    x
}

fn main() -> Unit {
    let t = (7,);
    print_int(first(t) + t.0)
}
