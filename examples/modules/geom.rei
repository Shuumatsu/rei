// geom builds on a sibling module: importing `mathx` makes its exported
// functions available as `mathx.<fn>`. The project builder compiles `mathx`
// first (topological order) so these calls resolve and type-check.
import "mathx"

pub fn square_area(side: Int) -> Int {
  mathx.square(side)
}

pub fn larger_area(a: Int, b: Int) -> Int {
  mathx.max2(square_area(a), square_area(b))
}
