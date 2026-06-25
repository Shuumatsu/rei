// shapes is a sibling module of this project (M-A): it compiles to its own Go
// package, and its `pub` type and functions are usable from main as
// `shapes.Shape` / `shapes.area`.
pub type Shape = Circle(Int) | Rect { width: Int, height: Int }

pub fn area(s: Shape) -> Int {
  match s {
    .Circle(r)              -> 3 * r * r
    .Rect { width, height } -> width * height
  }
}
