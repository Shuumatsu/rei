type Opt = Has(Int) | Empty

fn unwrap_or(o: Opt, d: Int) -> Int {
    if let .Has(x) = o { x } else { d }
}

fn set99(r: &mut Int) -> Unit {
    *r = 99;
}

fn main() -> Unit {
    let mut n = 10;
    set99(&mut n);
    print_int(unwrap_or(Opt::Has(7), 0) + n)
}
