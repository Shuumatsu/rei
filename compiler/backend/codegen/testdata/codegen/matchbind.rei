fn double_or_one(n: Int) -> Int {
    match n {
        0 -> 1,
        k -> k * 2
    }
}

fn label(s: String) -> String {
    match s {
        "" -> "empty",
        other -> other
    }
}

fn upper_a(c: Byte) -> Byte {
    match c {
        'a' -> 'A',
        other -> other
    }
}

fn main() -> Unit {
    print_int(double_or_one(0) + double_or_one(4));
    print_string(label(""));
    print_string(label("named"));
    print_int(if upper_a('a') == 'A' && upper_a('z') == 'z' { 1 } else { 0 })
}
