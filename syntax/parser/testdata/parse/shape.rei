type Shape = Circle(Float) | Rect(Float, Float)

pub fn area(s: Shape) -> Float {
    match s {
        .Circle(r)  -> 3.14159 * r * r,
        .Rect(w, h) -> w * h
    }
}

pub fn keys(m: Map<k, v>) -> List<k> where k: Comparable {
    let (a, _, c) = triple();
    a |> first
}
