fn rebind_param(x: Int) -> Int {
    let x = if x > 0 { x } else { 0 };
    x
}

fn inner_used(c: Bool) -> Int {
    let x = if c { let x = 1; x + 10 } else { 3 };
    x
}

fn inner_unused(c: Bool) -> Int {
    let x = if c { let x = 1; 2 } else { 3 };
    x
}

fn inner_match(n: Int) -> Int {
    let y = match n {
        0 -> { let y = 5; y },
        _ -> { let y = n * 2; let _ = y; 7 }
    };
    y
}

fn closure_shadow() -> Int {
    let x = 1;
    let f = |x: Int| x + 1;
    f(41)
}

fn main() -> Unit {
    let x = 1;
    let x = 2;
    print_int(x);
    print_int(rebind_param(5));
    print_int(inner_used(true));
    print_int(inner_unused(true));
    print_int(inner_match(0) + inner_match(4));
    print_int(closure_shadow())
}
