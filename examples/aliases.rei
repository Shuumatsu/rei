// Transparent type aliases: `using Name = T`.
//
// `using Name = T` makes `Name` a *synonym* for `T` — the two are fully
// interchangeable, with no conversion. This contrasts with `type Name = …`,
// which introduces a brand-new *nominal* type. An alias just gives a structural
// type an intention-revealing name.
//
// Run it:  rei run examples/aliases.rei

using Celsius = Int
using Scores = List<Int>

// A Celsius is an Int, so Int operations apply and Int values flow in directly —
// no `where` bound and no wrapping/unwrapping.
fn warmer(a: Celsius, b: Celsius) -> Celsius {
  if a > b { a } else { b }
}

// Scores is just List<Int>, so the list combinators work on it unchanged.
fn how_many(s: Scores) -> Int {
  s |> list.len
}

fn main() -> Unit {
  let t: Celsius = 20            // an Int literal is accepted as a Celsius
  print_int(warmer(t, 25))       // 25 — a Celsius flows where an Int is expected
  print_int(how_many([90, 80]))  // 2  — a List<Int> literal is accepted as Scores
}
