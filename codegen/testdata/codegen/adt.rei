type Shape = Circle(Float) | Rect { width: Float, height: Float }

type Color = Red | Green | Blue

pub fn area(s: Shape) -> Float {
    match s {
        .Circle(r)              -> 3.14159 * r * r,
        .Rect { width, height } -> width * height
    }
}

fn name(c: Color) -> Int {
    match c {
        .Red   -> 1,
        .Green -> 2,
        .Blue  -> 3
    }
}

fn main() -> Unit {
    let s = Shape::Circle(2.0);
    print_int(name(Color::Green))
}
