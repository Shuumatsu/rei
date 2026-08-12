fn safe_div(a: Int, b: Int) -> Result<Int, String> {
    if b == 0 { Err("div by zero") } else { Ok(a / b) }
}

fn compute(a: Int, b: Int, c: Int) -> Result<Int, String> {
    use x <- result::try(safe_div(a, b));
    use y <- result::try(safe_div(x, c));
    Ok(y + 1)
}

fn main() -> Unit {
    let r = match compute(100, 5, 2) {
        Ok(v) -> v,
        Err(_) -> -1
    };
    let bad = match compute(100, 0, 2) {
        Ok(v) -> v,
        Err(_) -> -99
    };
    print_int(r + bad)
}
