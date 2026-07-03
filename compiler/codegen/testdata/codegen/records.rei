type Point = { x: Int, y: Int }

type Box<a> = { value: a, tag: String }

pub fn shift(p: Point, dx: Int) -> Point {
    { ..p, x: p.x + dx }
}

fn main() -> Unit {
    let p = Point { x: 1, y: 2 };
    let q = shift(p, 10);
    let b = Box { value: q.y, tag: "hi" };
    print_int(q.x + b.value)
}
