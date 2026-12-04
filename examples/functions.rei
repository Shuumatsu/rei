// Functions (SYNTAX.md §9.1, TYPING.md §11).
//
// A top-level `fn` must annotate every parameter and its return type — the scheme
// is never inferred (closures and `let` bindings infer; top-level signatures do
// not). `pub` exports the function from its module. Functions are first-class:
// they have function types and can be passed and returned.
//
// Run it:  rei run examples/functions.rei

// A plain function. `pub` would export it; without it the function is private to
// the module (this file is a program, so privacy is moot, but the keyword is real
// — see modules/ for cross-module visibility).
fn add(a: Int, b: Int) -> Int {
    a + b
}

// Recursion: a function may call itself. The body is the block's final expression.
fn factorial(n: Int) -> Int {
    if n <= 1 { 1 } else { n * factorial(n - 1) }
}

// Mutual recursion across two top-level functions.
fn is_even(n: Int) -> Bool {
    if n == 0 { true } else { is_odd(n - 1) }
}
fn is_odd(n: Int) -> Bool {
    if n == 0 { false } else { is_even(n - 1) }
}

// Higher-order: a parameter of function type `fn(Int) -> Int`. Functions and
// closures (see closures.rei) both inhabit function types.
fn apply_twice(f: fn(Int) -> Int, x: Int) -> Int {
    f(f(x))
}

// Returning a function value. The returned closure captures `n`.
fn adder(n: Int) -> fn(Int) -> Int {
    |x: Int| x + n
}

// A function returning `Unit` is an ordinary function value: `report` passes
// wherever a `fn(Int) -> Unit` is expected, and calling it yields the `Unit` value.
fn report(n: Int) -> Unit {
    debug::printf("report n={}\n", n)
}

fn for_each(xs: Slice<Int>, f: fn(Int) -> Unit) -> Unit {
    let _ = slice::map(xs, f);
}

// Methods and constructors are first-class functions too: `Tagged.value` is a
// `fn(Tagged) -> Int` (the receiver is its first argument), and `Tagged.Tag` is a
// `fn(Int) -> Tagged`. Both can be passed wherever a function is expected.
type Tagged = Tag(Int)

impl Tagged {
    fn value(&self) -> Int {
        match self {
            .Tag(n) -> n
        }
    }
}

fn main() -> Unit {
    debug::printf("add={} factorial={}\n", add(2, 3), factorial(5));
    debug::printf("is_even(10)={} is_odd(10)={}\n", is_even(10), is_odd(10));

    // Pass a named function where a function type is expected.
    debug::printf("apply_twice(factorial,3)={}\n", apply_twice(factorial, 3));

    // Use a returned function.
    let add10 = adder(10);
    debug::printf("add10(5)={}\n", add10(5));

    // A constructor as a function value: build a list of Tagged from Ints, then a
    // method as a function value to read them back out — no closures written.
    let tagged = [1, 2, 3] |> slice::map(Tagged::Tag);
    let values = tagged |> slice::map(Tagged::value);
    debug::printf("round-trip count={}\n", values |> slice::len);

    // Store a method value and apply it explicitly (receiver first).
    let read = Tagged::value;
    debug::printf("read(Tag(42))={}\n", read(Tagged::Tag(42)));

    // A `Unit`-returning function as an argument, and its result as a value.
    for_each([1, 2], report);
    let reported = report(3);
    debug::printf("reported={}\n", reported)
}
