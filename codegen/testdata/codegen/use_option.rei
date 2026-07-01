fn half(n: Int) -> Option<Int> {
    if n % 2 == 0 { Some(n / 2) } else { None }
}

fn chain(n: Int) -> Option<Int> {
    use a <- option::then(half(n));
    use b <- option::then(half(a));
    Some(b + 1)
}

fn with_cb(x: Int, k: fn(Int) -> Int) -> Int {
    k(x + 10)
}

fn general(n: Int) -> Int {
    use v <- with_cb(n);
    v * 2
}

fn main() -> Unit {
    let r = match chain(8) { Some(v) -> v, None -> -1 };
    print_int(r + general(5))
}
