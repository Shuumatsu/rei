// Dynamic and the checked downcast (GRAMMAR.md §9.4; DYNAMICS.md §6).
//
// `Dynamic` is rei's view of Go's `any`/`interface{}` — the top of the FFI
// boundary. EVERY rei type coerces *into* Dynamic implicitly (Go auto-boxes any
// value), so a `Dynamic` parameter accepts anything. The reverse is never
// implicit: recover a concrete type with the checked downcast `as<T>(d)`, which
// yields `Option<T>` — `Some(v)` if the value really is a `T`, `None` otherwise.
// This is the only `Dynamic -> T` path; there is no unchecked cast.
//
// Run it:  rei run examples/dynamic.rei

// Coercion INTO Dynamic: an Int, a String, and a Bool all flow into a Dynamic
// parameter with no wrapping.
fn describe(d: Dynamic) -> String {
    // Recover concrete types by trying each downcast in turn.
    match as<Int>(d) {
        .Some(n) -> if n < 0 { "negative int" } else { "non-negative int" },
        .None -> match as<String>(d) {
            .Some(_) -> "a string",
            .None -> match as<Bool>(d) {
                .Some(b) -> if b { "true" } else { "false" },
                .None -> "something else"
            }
        }
    }
}

fn main() -> Unit {
    // Every value coerces into Dynamic — no annotation needed at the call site.
    debug::printf("{}\n", describe(42));
    debug::printf("{}\n", describe(-7));
    debug::printf("{}\n", describe("hello"));
    debug::printf("{}\n", describe(true));

    // A Dynamic binding holds a boxed value; `as<T>` checks at runtime.
    let boxed: Dynamic = 100;
    match as<Int>(boxed) {
        .Some(n) -> debug::printf("recovered Int {}\n", n),
        .None -> debug::printf("not an Int\n")
    };

    // A failed downcast yields None — asking for the wrong type is safe, not a crash.
    match as<String>(boxed) {
        .Some(s) -> debug::printf("recovered String {}\n", s),
        .None -> debug::printf("boxed was not a String\n")
    }
}
