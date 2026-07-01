type Point = { x: Int, y: Int }

type Shape = Circle(Float) | Rect(Float, Float)

fn main() -> Unit {
    let p = Point { x: 1, y: 2 };
    let s = Shape::Rect(3.0, 4.0);
    let opt = Some(42);
    let pair = (7, "hi");
    let xs = [10, 20, 30];
    debug::print(p);
    debug::print(opt);
    debug::print(pair);
    debug::print(xs);
    debug::printf("shape={} list={}", s, xs);
    debug::printf("literal {{braces}} and value {}", p)
}
