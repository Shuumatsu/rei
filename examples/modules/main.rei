// The entry module: it defines `main`, so it compiles to Go `package main`
// while the others become their own packages. It imports two sibling modules
// and calls their exported functions. Build/run the whole project by directory:
//
//   rei run examples/modules
import "geom"
import "mathx"

fn main() -> Unit {
  print_int(geom.square_area(5))    // 25
  print_int(geom.larger_area(3, 7)) // 49
  print_int(mathx.cube(3))          // 27
}
