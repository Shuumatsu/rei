// Per-arm scoping (REVIEW.md #1). A match arm that binds a name shadowing an
// outer parameter must not leak its rename into a later arm; sibling arms that
// bind the same name must not gratuitously rename it.
type T = A(Int) | B(Int) | C

// shadow: arm .A binds `x`, shadowing the parameter `x`; arm .C references the
// outer `x`. The .A binding must stay confined to its own arm.
fn shadow(s: T, x: Int) -> Int {
    match s {
        .A(x) -> x + x,
        .B(y) -> y + x,
        .C   -> x
    }
}

// siblings: two arms both bind `n`; neither should be renamed to `n__1`.
fn siblings(s: T) -> Int {
    match s {
        .A(n) -> n + 1,
        .B(n) -> n + 2,
        .C   -> 0
    }
}

// value-switch arms binding the same name on a Bool scrutinee.
fn vswitch(b: Bool) -> Int {
    match b {
        true  -> 1,
        false -> 2
    }
}

fn main() -> Unit {
    print_int(shadow(T::A(3), 100) + siblings(T::B(5)) + vswitch(true))
}
