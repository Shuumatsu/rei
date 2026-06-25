import "strconv"

type Tree<a> = Leaf | Node { left: Tree<a>, value: a, right: Tree<a> }

fn sum(t: Tree<Int>) -> Int {
  match t {
    .Leaf -> 0
    .Node { left, value, right } -> sum(left) + value + sum(right)
  }
}

fn parse_sum(a: String, b: String) -> Result<Int, Error> {
  // strconv.atoi is a Go `(int, error)` function, which the FFI surfaces as the
  // nil-safe shape `(Int, Option<Error>)`; result.from_go folds that into a
  // Result so `use`/result.try can chain it (DYNAMICS.md §6).
  use x <- result.try(result.from_go(strconv.atoi(a)))
  use y <- result.try(result.from_go(strconv.atoi(b)))
  Ok(x + y)
}

fn main() -> Unit {
  let t = Tree.Node { left: Tree.Leaf, value: 10, right: Tree.Node { left: Tree.Leaf, value: 20, right: Tree.Leaf } }
  let parsed = match parse_sum("3", "4") { Ok(v) -> v, Err(_) -> 0 }
  let mapped = [1, 2, 3] |> list.map(|n| n * n) |> list.len
  print_int(sum(t) + parsed + mapped)
}
