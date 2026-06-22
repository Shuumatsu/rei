// mathx is a leaf module: a directory project (examples/modules) holds one
// module per .rei file, and each `pub fn` here is callable from a sibling module
// as `mathx.<fn>`. `cube` calls `square` within the module without a qualifier.
pub fn square(n: Int) -> Int {
  n * n
}

pub fn cube(n: Int) -> Int {
  n * square(n)
}

pub fn max2(a: Int, b: Int) -> Int {
  if a > b { a } else { b }
}
