// A sum type mixing a positional variant and a record variant. Exercises
// record-form construction `Shape.Rect { … }` and the record-form match arm
// `.Rect { width, height }`, alongside the positional `Circle`.
type Shape = Circle(Int) | Rect { width: Int, height: Int }

fn area(s: Shape) -> Int {
    match s {
        .Circle(r)              -> 3 * r * r,
        .Rect { width, height } -> width * height
    }
}

fn main() -> Unit {
    print_int(area(Shape::Circle(5)) + area(Shape::Rect { width: 3, height: 4 }))
}
