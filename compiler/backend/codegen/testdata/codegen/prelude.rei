fn safe_div(a: Int, b: Int) -> Result<Int, String> {
    if b == 0 {
        Err("divide by zero")
    } else {
        Ok(a / b)
    }
}

fn describe(o: Option<Int>) -> Int {
    match o {
        Some(x) -> x,
        None -> -1
    }
}

fn main() -> Unit {
    let xs = [1, 2, 3, 4];
    let doubled = xs |> slice::map(|n| n * 2);
    let total = doubled |> slice::filter(|n| n > 4) |> slice::len;
    let r = safe_div(20, 4);
    let v = match r {
        Ok(n) -> n,
        Err(_) -> 0
    };
    let opt = Some(100) |> option::map(|n| n + 1);
    print_int(total + v + describe(opt))
}
