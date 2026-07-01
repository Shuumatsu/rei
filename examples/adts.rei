// Algebraic data types — sum types (GRAMMAR.md §9.1; DYNAMICS.md §3).
//
// `type D = C1 | C2(T, …) | C3 { f: T, … }` declares a *sum*: a value is exactly
// one of finitely many variants. A variant is niladic (`C1`), positional
// (`C2(T,…)`, fields by order), or record-form (`C3 { f: T }`, named fields).
// Constructors are namespaced under the type and matched exhaustively. ADTs lower
// to a sealed Go interface with one struct per variant.
//
// Run it:  rei run examples/adts.rei

// Niladic variants — a plain enumeration. (A single-variant type needs a payload
// or a second variant; a bare `type T = C` is read as a type alias.)
type Color = Red | Green | Blue

// A mix of variant shapes in one type: positional, record-form, and niladic.
type Shape =
    | Circle(Int)                      // positional: one unlabeled field (the radius)
    | Rect { width: Int, height: Int } // record-form: named fields
    | Empty                            // niladic: no payload

// Match binds a positional variant's fields by position `.Circle(r)`, a record
// variant's fields by label `.Rect { width, height }`, and a niladic variant by
// name. The leading-dot `.Circle` form lets the owning type come from context.
fn area(s: Shape) -> Int {
    match s {
        .Circle(r) -> 3 * r * r,
        .Rect { width, height } -> width * height,
        .Empty -> 0
    }
}

fn color_code(c: Color) -> Int {
    match c {
        .Red -> 0xFF0000,
        .Green -> 0x00FF00,
        .Blue -> 0x0000FF
    }
}

fn main() -> Unit {
    // Qualified construction `Type.Variant`. Each form matches its declaration.
    let shapes = [Shape::Circle(5), Shape::Rect { width: 3, height: 4 }, Shape::Empty];
    debug::printf("areas: {} {} {}\n",
        area(shapes[0]), area(shapes[1]), area(shapes[2]));

    // Contextual construction `.Variant`: the type is known from the annotation, so
    // the `Color.` prefix can be dropped.
    let favorite: Color = .Green;
    debug::printf("favorite code={}\n", color_code(favorite));

    // ADT values are ordinary values: stored in lists, passed to functions, matched.
    let total = area(Shape::Circle(2)) + area(Shape::Rect { width: 10, height: 2 });
    debug::printf("total={}\n", total)
}
