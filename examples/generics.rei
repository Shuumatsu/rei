// Generics (GRAMMAR.md §9.1; STATICS.md §4–§5, §7).
//
// Type variables are lowercase and *implicit*: a definition is generic whenever
// its signature mentions one — there is no `[T]` / `<T>` parameter list to
// declare. `where` states the bounds (Rust-style), and every bound is explicit.
//
// Run it:  rei run examples/generics.rei

// A generic ADT. Its parameter `a` is in scope in its `impl` block.
type Box<a> = MkBox(a)

// Methods on a generic type. The receiver carries the owner's parameters (`a`),
// and a method may also introduce *its own* type parameters — a generic method.
// `map`'s result element type `b` is the method's own: it appears only in `map`,
// not on `Box`. (A Go method cannot declare type parameters, so a generic method
// lowers to a free function taking the receiver as its first argument, with the
// extra parameters erased to `any` on the method itself — invisible at the source
// level, where the call stays fully typed.)
impl Box<a> {
    fn get(&self) -> a {
        match self {
            .MkBox(v) -> v
        }
    }

    fn map(&self, f: fn(a) -> b) -> Box<b> {
        match self {
            .MkBox(v) -> Box::MkBox(f(v))
        }
    }
}

// A generic type may declare bounds on its parameters; its methods inherit them.
// `Pair`'s `t: Ord` is in scope inside `larger`, so the method can use `>` without
// restating the bound (a method never adds bounds of its own).
type Pair<t> where t: Ord = MkPair(t, t)

impl Pair<t> {
    fn larger(&self) -> t {
        match self {
            .MkPair(x, y) -> if x > y { x } else { y }
        }
    }
}

// A `where` bound: `Ord` permits `<`/`>` and sorting. Using `>` without declaring
// `t: Ord` would be a compile error that names the missing bound.
fn largest(a: t, b: t) -> t where t: Ord {
    if a > b { a } else { b }
}

// Bounds compose with `+`. Here `t` must be ordered (for `>`); the value is just
// returned, so nothing else is required.
fn clamp_low(x: t, lo: t) -> t where t: Ord {
    largest(x, lo)
}

// `Comparable` is the bound for `==` (and for use as a `Map` key); `Ord` implies
// it. Built-in types are Comparable; a user type gains it via `derive(Eq)`.
fn same(a: t, b: t) -> Int where t: Comparable {
    if a == b { 1 } else { 0 }
}

fn main() -> Unit {
    // A generic method `map` on a generic type: `a` (the element) comes from the
    // receiver, `b` (the result element) is the method's own type parameter,
    // inferred from the closure per call.
    let b = Box::MkBox(21);
    let doubled = b.map(|n| n * 2);
    print_int(doubled.get()); // 42

    // The same `map` at a different instantiation — here it even changes the
    // element type (Int -> String length is contrived; stay Int for clean output).
    let nested = Box::MkBox(3).map(|n| n + 4);
    print_int(nested.get()); // 7

    // Bounded generic functions: Ord (`>`) and Comparable (`==`).
    print_int(largest(7, 3));    // 7
    print_int(clamp_low(2, 10)); // 10
    print_int(same(5, 5));       // 1
    print_int(same(5, 6));       // 0

    // A generic type whose method inherits the type's `t: Ord` bound.
    print_int(Pair::MkPair(3, 9).larger()) // 9
}
