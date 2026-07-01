// Plain-record destructuring in `match`: `{ x, y }` binds the record's fields
// (field-punning), and `{ x: a }` binds a sub-pattern to a named field.
type Point = { x: Int, y: Int }

fn sum(p: Point) -> Int {
    match p {
        { x, y } -> x + y
    }
}

fn first(p: Point) -> Int {
    match p {
        { x: a, y: _ } -> a
    }
}

fn main() -> Unit {
    let p = Point { x: 3, y: 4 };
    print_int(sum(p) + first(p))
}
