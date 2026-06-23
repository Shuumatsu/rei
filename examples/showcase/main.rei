// One example exercising all three milestones of the rei module system. Build
// and run the whole project by directory:
//
//   rei run examples/showcase
//
//   M-A  module system : `shapes` is a sibling module; its `pub` ADT `Shape` is
//                        constructed and its `area` called across the module
//                        boundary (each module compiles to its own Go package).
//   M-B  prelude in rei : Option and its combinators come from the rei standard
//                        library (internal/stdlib), not hardcoded Go — used here
//                        via `Some`/`None`, `option.map`, and a `match`.
//   M-C  .d.rei interop : `rei.example/geomkit` is an external rei library,
//                        depended on through go.mod and type-checked against its
//                        published geomkit.d.rei — its source is never read here.
import "shapes"
import "rei.example/geomkit"

fn safe_div(a: Int, b: Int) -> Option<Int> {
  if b == 0 { None } else { option.then(Some(a / b), |n| Some(n)) }
}

fn main() -> Unit {
  // M-A: construct a sibling module's ADT and call its function.
  let c: shapes.Shape = .Circle(5)
  print_int(shapes.area(c)) // 75

  // M-C: call into the external library, resolved via its .d.rei.
  print_int(geomkit.scale(shapes.area(c), 2)) // 150

  // M-B: the prelude (Option + option.map) is rei, used through a pipeline.
  let bumped = safe_div(84, 2) |> option.map(|n| n + 1)
  match bumped {
    .Some(v) -> print_int(v) // 43
    .None    -> print_int(0 - 1)
  }
}
