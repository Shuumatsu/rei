// Shapes: an algebraic data type matched with leading-dot constructors.
// (See examples/interfaces.rei and examples/generics.rei for the interface and
// generics features; this file is the ADT + bound basics.)
type Shape = Circle(Int) | Rect { width: Int, height: Int }

pub fn area(s: Shape) -> Int {
  match s {
    .Circle(r)               -> 3 * r * r
    .Rect { width, height }  -> width * height
  }
}

// A generic function constrained by a declared `where` bound.
fn max(a: t, b: t) -> t where t: Ord {
  if a > b { a } else { b }
}

fn main() -> Unit {
  let shapes = [Shape.Circle(2), Shape.Rect { width: 3, height: 4 }, Shape.Circle(5)]
  let count = shapes |> list.map(|s| area(s)) |> list.len
  let biggest = max(area(Shape.Circle(5)), area(Shape.Rect { width: 3, height: 4 }))
  print_int(count)
  print_int(biggest)
}
