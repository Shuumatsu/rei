// Generics in rei.
//
// Type variables are lowercase and *implicit*: a definition is generic whenever
// its signature mentions one — there is no `[T]` / `<T>` parameter list to
// declare. `where` states the bounds (Rust-style), and every bound is explicit.
//
// Run it:  rei run examples/generics.rei

// A generic ADT. Its parameter `a` is in scope in its `impl` block.
type Box<a> = MkBox(value: a)

// Methods on a generic type: the receiver carries the owner's parameters, and a
// method may use only those parameters (`a` here). A method that needed its own
// type parameter would be a *generic method* — which Go can't represent — so such
// an operation is written as a free function instead (see `box_map`).
impl Box<a> {
  fn get(&self) -> a {
    match self {
      .MkBox(v) -> v
    }
  }
}

// `box_map` introduces its own result element type `b`, so it is a free function,
// not a method. Free functions are where rei's "generic operations" (map, filter,
// fold, …) live.
fn box_map(b: Box<a>, f: fn(a) -> b) -> Box<b> {
  Box.MkBox(f(b.get()))
}

// A generic type may declare bounds on its parameters; its methods inherit them.
// `Pair`'s `t: Ord` is in scope inside `larger`, so the method can use `>` without
// restating the bound (a method never adds bounds of its own).
type Pair<t> where t: Ord = MkPair(a: t, b: t)

impl Pair<t> {
  fn larger(&self) -> t {
    match self {
      .MkPair(x, y) -> if x > y { x } else { y }
    }
  }
}

// A `where` bound: `Ord` permits `<`/`>` and sorting. Using `>` without declaring
// `t: Ord` would be a compile error that names the missing bound.
fn largest(a: t, b: t) -> t where t: Ord {
  if a > b { a } else { b }
}

// Bounds compose with `+`. Here `t` must be ordered (for `>`); the value is just
// returned, so nothing else is required.
fn clamp_low(x: t, lo: t) -> t where t: Ord {
  largest(x, lo)
}

// `Comparable` is the bound for `==` (and for use as a `Map` key); `Ord` implies
// it. Built-in types are Comparable; a user type gains it via `derive(Eq)`.
fn same(a: t, b: t) -> Int where t: Comparable {
  if a == b { 1 } else { 0 }
}

fn main() -> Unit {
  // Methods on a generic type, and a generic free function over it.
  let b = Box.MkBox(21)
  let doubled = box_map(b, |n| n * 2)
  print_int(doubled.get()) // 42

  // The same `box_map` at a different instantiation (Int -> Int again here, but
  // `b` could be any type): inference solves the type variables per call.
  let nested = box_map(Box.MkBox(3), |n| n + 4)
  print_int(nested.get()) // 7

  // Bounded generic functions: Ord (`>`) and Comparable (`==`).
  print_int(largest(7, 3))    // 7
  print_int(clamp_low(2, 10)) // 10
  print_int(same(5, 5))       // 1
  print_int(same(5, 6))       // 0

  // A generic type whose method inherits the type's `t: Ord` bound.
  print_int(Pair.MkPair(3, 9).larger()) // 9
}
