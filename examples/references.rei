// References and mutability (GRAMMAR.md §9.2, §9.3; STATICS.md §10).
//
// rei has no `Ref` type and no nil. Mutability is `let mut` together with two
// reference forms: `&x` is a shared (read-only) reference, `&mut x` a read-write
// one. `*r` dereferences (usually implicit through `.`). A write through a `&mut`
// updates the original place. The language enforces mutability but NOT exclusivity
// — several `&mut` to one cell may coexist. Both forms lower to a Go pointer.
//
// Run it:  rei run examples/references.rei

// A function that mutates its argument in place takes a `&mut` and writes through
// it with `*r = …` (or `*r += …`). The write updates the caller's variable.
fn set(r: &mut Int, v: Int) -> Unit {
    *r = v
}

fn increment(r: &mut Int) -> Unit {
    *r += 1
}

// A shared reference `&Int` can be read (dereferenced) but not written.
fn read_doubled(r: &Int) -> Int {
    *r * 2
}

fn main() -> Unit {
    // Take a shared reference and dereference it explicitly with `*`.
    let n = 21
    let view = &n
    debug::printf("*view={} doubled={}\n", *view, read_doubled(&n))

    // `&mut` requires a `mut` place. Pass it to a function that writes through it;
    // the write reaches the original `count`.
    let mut count = 0
    set(&mut count, 10)
    increment(&mut count)
    increment(&mut count)
    debug::printf("count={}\n", count) // 12

    // No exclusivity: two `&mut` to the same cell coexist; both reach `shared`.
    let mut shared = 0
    set(&mut shared, 1)
    set(&mut shared, 2)
    debug::printf("shared={}\n", shared) // 2

    // `unsafe { … }` is a block that signals intent to perform low-level or
    // unchecked operations. In v1 it grants no extra power — it simply evaluates to
    // its block's value — but it documents intent and reserves the syntax.
    let viewed = unsafe { read_doubled(&shared) }
    debug::printf("unsafe view={}\n", viewed) // 4

    // (Note: `*r = e` as a statement is written inside a function body, as above. At
    // the start of a block line a leading `*` would continue the previous line as a
    // multiplication — §7c — so reference writes live in small helper functions.)
}
