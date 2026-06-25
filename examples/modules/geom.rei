// geom imports a sibling module (mathx) and exports a type of its own. A `pub
// type` is usable from other modules as `geom.Shape` — including construction
// and pattern matching. The project builder compiles mathx first (topological
// order), so the cross-module calls into it resolve and type-check.
import "mathx"

pub type Shape = Circle(Int) | Rect { width: Int, height: Int }

pub fn area(s: Shape) -> Int {
  match s {
    .Circle(r)              -> 3 * mathx.square(r)
    .Rect { width, height } -> width * height
  }
}

pub fn larger(a: Shape, b: Shape) -> Int {
  mathx.max2(area(a), area(b))
}
