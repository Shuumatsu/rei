// `let` destructuring lowers through the shared lowerPattern, so a nested record
// inside a tuple pattern and a top-level record pattern both bind their fields.
// (These previously emitted a placeholder comment that referenced unbound names,
// producing non-compiling Go.)
type Point = { x: Int, y: Int }

fn fromTuple() -> Int {
    let (b, { x, y }) = (4, Point { x: 5, y: 6 });
    b + x + y
}

fn fromRecord() -> Int {
    let { x, y } = Point { x: 11, y: 22 };
    x + y
}

fn main() -> Unit {
    print_int(fromTuple() + fromRecord())
}
