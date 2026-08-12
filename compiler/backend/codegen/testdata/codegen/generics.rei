fn id(x: a) -> a {
    x
}

fn first(p: a, q: b) -> a {
    p
}

fn max3(a: t, b: t, c: t) -> t where t: Ord {
    a
}

fn main() -> Unit {
    print_int(id(42))
}
