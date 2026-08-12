// if-let per-branch scoping (REVIEW.md #1). The matched branch binds `x`,
// shadowing the parameter `x`; the else branch must reference the outer `x`,
// not the (now out-of-scope) matched binding.
type Opt = Has(Int) | Empty

fn pick(o: Opt, x: Int) -> Int {
    if let .Has(x) = o { x + x } else { x }
}

fn main() -> Unit {
    print_int(pick(Opt::Has(3), 100) + pick(Opt::Empty, 100))
}
