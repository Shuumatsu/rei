// Bindings, mutation, and blocks (GRAMMAR.md §9.3, STATICS.md §8).
//
// `let` introduces an immutable binding; `let mut` a mutable one. A later `let`
// of the same name *shadows* (a new binding, possibly a new type); `=` *assigns*
// (only to a `mut` place, keeping its type). A block is an expression whose value
// is its final expression.
//
// Run it:  rei run examples/bindings.rei

fn main() -> Unit {
    // Immutable by default. The type is inferred; an annotation is optional.
    let x = 7;
    let label: String = "count";
    debug::printf("{}={}\n", label, x);

    // Type ascription `(e : T)` pins an expression's type inline — the expression
    // form of an annotation. It supplies a type argument where inference has nothing
    // to go on (an empty list, a bare `None`), since rei has no turbofish.
    let empty = ([] : Slice<Int>);
    let absent = (None : Option<Int>);
    debug::printf("empty len={} absent.or=99 -> {}\n", empty |> slice::len, option::or(absent, 99));

    // `let mut` allows assignment. Compound assignment (+= -= *= …) updates in place.
    let mut total = 0;
    total = 10;
    total += 5;      // 15
    total *= 2;      // 30
    total -= 1;      // 29
    debug::printf("total={}\n", total);

    // Shadowing: a new `let` reuses the name as a fresh binding. Unlike assignment,
    // it may change the type — here Int, then String — without `mut`. Each `v`
    // refers to the binding in scope at that point.
    let v = 42;
    debug::printf("v (int)={}\n", v);
    let v = "now a string";
    debug::printf("v (string)={}\n", v);

    // A block `{ … }` is an expression: its value is the trailing expression (the
    // one with no separator after it). Earlier statements set up locals.
    let area = {
        let w = 3;
        let h = 4;
        w * h
    };
    debug::printf("area={}\n", area);

    // Blocks nest and scope their bindings; the inner `x` does not leak out.
    let outer = {
        let x = 100;
        x + 1
    };
    debug::printf("outer={} (original x still {})\n", outer, x)
}
