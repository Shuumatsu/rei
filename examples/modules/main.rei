// The entry module imports two siblings. It uses geom's exported *type*
// directly — naming `geom.Shape`, constructing values contextually (`.Circle`,
// `.Rect`), and passing them to geom's functions — and calls mathx straight
// through. Build/run the whole project by directory:
//
//   rei run examples/modules
import "geom"
import "mathx"

fn main() -> Unit {
  let c: geom.Shape = .Circle(5)
  let r: geom.Shape = .Rect { width: 3, height: 4 }
  print_int(geom.area(c))      // 3 * square(5) = 75
  print_int(geom.area(r))      // 3 * 4 = 12
  print_int(geom.larger(c, r)) // max(75, 12) = 75
  print_int(mathx.square(9))   // 81
}
