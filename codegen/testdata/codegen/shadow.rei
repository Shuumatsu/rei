fn f(x: Int) -> Int {
    let x = x + 1;
    let x = x * 2;
    let x = x + 100;
    x
}

fn main() -> Unit {
    print_int(f(5))
}
