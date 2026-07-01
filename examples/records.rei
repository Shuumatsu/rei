// Records (GRAMMAR.md §9.1, §9.4; DYNAMICS.md §3 — a record lowers to a Go struct).
//
// A record type `type D = { f: T, … }` is a product with named fields. Construct
// with `D { f: e, … }`, read with `.field`, and build a modified copy with the
// update form `{ ..base, f: e }`. Field-punning `D { x }` is shorthand for
// `D { x: x }`. Methods on records live in methods.rei.
//
// Run it:  rei run examples/records.rei

type Point = { x: Int, y: Int }

// Records nest: a field may itself be a record.
type Rect = { origin: Point, width: Int, height: Int }

fn area(r: Rect) -> Int {
    r.width * r.height
}

fn main() -> Unit {
    // Construction and field access.
    let p = Point { x: 3, y: 4 };
    debug::printf("p = ({}, {})\n", p.x, p.y);

    // Field-punning: with locals named like the fields, `Point { x, y }` means
    // `Point { x: x, y: y }`.
    let x = 10;
    let y = 20;
    let q = Point { x, y };
    debug::printf("q = ({}, {})\n", q.x, q.y);

    // Functional update: `{ ..base, f: e }` copies `base` and overrides fields. The
    // type is inferred from the base; `p` is unchanged.
    let p2 = { ..p, x: 99 };
    debug::printf("p2 = ({}, {}); p still ({}, {})\n", p2.x, p2.y, p.x, p.y);

    // Nested records, accessed by chaining `.`.
    let r = Rect { origin: Point { x: 0, y: 0 }, width: 6, height: 7 };
    debug::printf("rect at ({}, {}) area={}\n", r.origin.x, r.origin.y, area(r));

    // A `mut` record allows in-place field assignment (a `mut` place — see
    // references.rei). Compound assignment works on fields too.
    let mut counter = Point { x: 0, y: 0 };
    counter.x += 5;
    counter.y = counter.x * 2;
    debug::printf("counter = ({}, {})\n", counter.x, counter.y)
}
