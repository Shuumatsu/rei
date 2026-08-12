// Range slicing on the Slice builtin: half-open `a..b`, inclusive `a..=b`, and the
// open-ended forms, plus a `&mut` slice view (erased to a bare Go reslice, since a
// Go slice header already aliases its backing array).
fn fill(s: &mut Slice<Int>) -> Unit {
    s[0] = 99;
}

fn ranges(xs: Slice<Int>) -> Int {
    let a = xs[1..3];
    let b = xs[0..=2];
    let c = xs[2..];
    let d = xs[..2];
    let e = xs[..];
    slice::len(a) + slice::len(b) + slice::len(c) + slice::len(d) + slice::len(e)
}

fn main() -> Unit {
    let mut xs = [10, 20, 30, 40];
    fill(&mut xs[1..3]);
    print_int(ranges(xs) + xs[1])
}
