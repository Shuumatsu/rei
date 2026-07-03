// The `option` module of the rei standard library, written in rei itself and
// auto-imported as part of the prelude. Option models a value that may be
// absent; its `Some`/`None` constructors are available unqualified everywhere.
pub type Option<a> = Some(a) | None

// map applies f to the contained value, if any.
pub fn map(o: Option<a>, f: fn(a) -> b) -> Option<b> {
    match o {
        .Some(x) -> Some(f(x)),
        .None    -> None
    }
}

// then chains an Option-returning step (monadic bind); the `use` form specializes
// to an early `None` return.
pub fn then(o: Option<a>, f: fn(a) -> Option<b>) -> Option<b> {
    match o {
        .Some(x) -> f(x),
        .None    -> None
    }
}

// or returns the contained value, or `fallback` when absent.
pub fn or(o: Option<a>, fallback: a) -> a {
    match o {
        .Some(x) -> x,
        .None    -> fallback
    }
}
