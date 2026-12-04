type Shape = Circle(Int) | Square(Int)

impl Shape {
    fn show(&self) -> Unit {
        match self {
            .Circle(r) -> print_int(r),
            .Square(s) -> print_int(s * s)
        }
    }
}

interface Shower {
    fn show(&self) -> Unit
}

type Counter = { n: Int }

impl Counter {
    fn show(&self) -> Unit { print_int(self.n) }
    fn bump(&mut self) -> Unit { self.n = self.n + 1 }
}

fn work() -> Unit { print_string("work") }

fn twice(f: fn() -> Unit) -> Unit {
    f();
    f()
}

fn apply(f: fn(a) -> b, x: a) -> b { f(x) }

fn pick(loud: Bool) -> fn(Int) -> Unit {
    if loud { print_int } else { |n| () }
}

fn show_all(xs: Slice<Shower>) -> Unit {
    let _ = slice::map(xs, |x| x.show());
}

fn main() -> Unit {
    twice(work);
    let u = work();
    let v = apply(pick(true), 3);
    let w = if u == v { print_string("same") } else { () };
    let mut c = Counter { n: 1 };
    c.bump();
    show_all([c, Shape::Square(2)]);
    let hooks: Slice<fn() -> Unit> = [work, || print_string("closure")];
    let _ = slice::map(hooks, |h| h());
    w
}
