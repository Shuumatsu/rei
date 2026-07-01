type Point = { x: Int, y: Int } derive(Show)

type Shape = Circle(Int) | Rect(Int, Int) derive(Show)

fn main() -> Unit {
    let p = Point { x: 1, y: 2 };
    let c = Shape::Circle(5);
    debug::print(p);
    debug::print(c)
}
