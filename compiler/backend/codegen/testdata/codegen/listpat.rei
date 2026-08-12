// List patterns in match: the empty-list arm `[]`, a fixed-length arm `[x]`, and
// a head-pair + rest arm `[x, y, ..rest]` that binds the spread tail. Each arm
// emits its own length test; `..rest` binds the remaining slice (used via
// list.len).
fn classify(xs: Slice<Int>) -> Int {
    match xs {
        [] -> 0,
        [x] -> x,
        [x, y, ..rest] -> x + y + slice::len(rest),
        _ -> 99
    }
}

fn main() -> Unit {
    print_int(classify(([] : Slice<Int>)) + classify([7]) + classify([2, 3, 4, 5]))
}
