import "strconv"

type Tree<a> = Leaf | Node(left: Tree<a>, value: a, right: Tree<a>)

fn sum(t: Tree<Int>) -> Int {
  match t {
    .Leaf -> 0
    .Node(l, v, r) -> sum(l) + v + sum(r)
  }
}

fn parse_sum(a: String, b: String) -> Result<Int, Error> {
  use x <- result.try(strconv.atoi(a))
  use y <- result.try(strconv.atoi(b))
  Ok(x + y)
}

fn main() -> Unit {
  let t = Tree.Node(Tree.Leaf, 10, Tree.Node(Tree.Leaf, 20, Tree.Leaf))
  let parsed = match parse_sum("3", "4") { Ok(v) -> v, Err(_) -> 0 }
  let mapped = [1, 2, 3] |> list.map(|n| n * n) |> list.len
  print_int(sum(t) + parsed + mapped)
}
