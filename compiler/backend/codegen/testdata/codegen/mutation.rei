type Counter = { value: Int }

fn bump(c: &mut Counter) -> Unit {
    c.value = c.value + 1;
}

fn double(x: Int) -> Int { x * 2 }
fn inc(x: Int) -> Int { x + 1 }

fn main() -> Unit {
    let mut total = 0;
    total += 5;
    total = total * 2;
    let piped = 3 |> double |> inc;
    print_int(total + piped)
}
