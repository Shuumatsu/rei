// A 1-tuple `(x,)` must parse as a tuple, not a parenthesized expression; the
// `(T,)` type and `(p,)` pattern forms likewise carry exactly one element.
fn f() -> (Int,) {
    let t = (1,);
    let (x,) = t;
    (x,)
}
