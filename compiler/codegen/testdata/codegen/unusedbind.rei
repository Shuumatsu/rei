// Unused ADT-payload match bindings (REVIEW.md Addendum #24). A bound payload
// name that the arm body never uses must still compile: codegen emits a
// `_ = name` suppressor so Go's "declared and not used" rule is satisfied. This
// mirrors the tuple-bind path and composes with the per-arm scoping of #1.
type T = A(Int) | B
type Pair = Two(Int, Int) | Zero
type Box = Cell { value: Int, tag: Int } | Empty

// unused: the .A payload `n` is never used -> must emit `_ = n`.
fn unused(t: T) -> Int {
    match t {
        .A(n) -> 5,
        .B   -> 6
    }
}

// used: the .A payload `n` is used -> emits the name (and a harmless suppressor).
fn used(t: T) -> Int {
    match t {
        .A(n) -> n + 1,
        .B   -> 0
    }
}

// mixed: positional `.Two(x, y)` uses x but not y -> y must be suppressed.
fn mixed(p: Pair) -> Int {
    match p {
        .Two(x, y) -> x,
        .Zero      -> 0
    }
}

// recordUnused: record-variant field binds `value`/`tag`; `tag` is unused.
fn record_unused(b: Box) -> Int {
    match b {
        .Cell { value, tag } -> value,
        .Empty               -> 0
    }
}

// nested: a match whose arm body is itself a match binding an unused payload.
fn nested(t: T, p: Pair) -> Int {
    match t {
        .A(n) -> match p {
            .Two(x, y) -> x,
            .Zero      -> 0
        },
        .B -> 0
    }
}

fn main() -> Unit {
    print_int(unused(T::A(1)) + used(T::A(2)) + mixed(Pair::Two(3, 4)));
    print_int(record_unused(Box::Cell { value: 7, tag: 9 }) + nested(T::A(1), Pair::Two(5, 6)))
}
