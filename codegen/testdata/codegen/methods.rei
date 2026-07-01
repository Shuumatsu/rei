type Point = { x: Int, y: Int } derive(Show, Eq)

interface Area {
    fn area(&self) -> Int
}

type Shape = Square(Int) | Wide(Int, Int)

impl Point {
    fn manhattan(&self) -> Int {
        self.x + self.y
    }
}

impl Shape {
    fn area(&self) -> Int {
        match self {
            .Square(s) -> s * s,
            .Wide(w, h) -> w * h
        }
    }
}

fn main() -> Unit {
    let p = Point { x: 3, y: 4 };
    let sq = Shape::Square(5);
    print_int(p.manhattan() + sq.area())
}
