// If-chain match lowering (REVIEW.md codegen L4). Guards, list patterns, and
// nested refutable sub-patterns route through the if-chain emitter. The emitted
// Go must skip the `if true { … }` wrapper for a guarded irrefutable arm and drop
// no-op per-arm blocks, while staying correct and gofmt-clean.
type Color = Red | Green | Blue

// guarded: the catch-all binder arm `c if positive(...)` is irrefutable, so its
// pattern condition is nil; only the guard remains. The emitter must NOT wrap it
// in `if true { … }`.
fn classify(c: Color, flag: Bool) -> Int {
    match c {
        .Red               -> 1,
        .Green if flag     -> 2,
        .Green             -> 3,
        other if flag      -> 4,
        _                  -> 5
    }
}

// list patterns force the if-chain: an empty-list arm and a head/tail arm. Each
// arm's length test becomes the `if cond`; the head/tail arm's binders sit inside
// that `if`'s block, so no outer `if true` or no-op block is emitted.
fn sum_head(xs: Slice<Int>) -> Int {
    match xs {
        [h, ..t]    -> h,
        _           -> 0
    }
}

// nested refutable sub-pattern (`.Some(true)`) also routes through the if-chain.
type Flag = On | Off

fn nested(o: Option<Flag>) -> Int {
    match o {
        Some(.On)   -> 1,
        Some(_)     -> 2,
        None        -> 0
    }
}

fn main() -> Unit {
    print_int(classify(Color::Green, true) + sum_head([1, 2, 3]) + nested(Some(Flag::On)))
}
