// mathx is a leaf module: small integer helpers. In a directory project each
// .rei file is a module, and every `pub fn` here is callable from a sibling
// module as `mathx.<fn>`.
pub fn square(n: Int) -> Int {
  n * n
}

pub fn max2(a: Int, b: Int) -> Int {
  if a > b { a } else { b }
}
