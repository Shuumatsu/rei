// geomkit is a standalone rei library, built and "published" separately. A
// consuming project depends on it through go.mod and type-checks against the
// generated geomkit.d.rei — never seeing this source (M-C).
pub fn scale(n: Int, factor: Int) -> Int {
  n * factor
}

