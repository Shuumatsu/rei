// Interfaces (GRAMMAR.md §9.1; STATICS.md §5–§6).
//
// Interfaces in rei are *structural* (Go's model): a type satisfies an interface
// by having the matching methods — there is no `impl I for T` declaration. One
// `interface` plays two roles: a generic bound (static dispatch) and a value type
// (dynamic dispatch).
//
// Run it:  rei run examples/interfaces.rei

interface Area {
    fn area(&self) -> Int
}

// Interface embedding: `Solid`'s method set is `Area`'s plus its own. The `: A + B`
// header reuses the `+` from `where` bounds (Go's rule, rei's syntax).
interface Solid: Area {
    fn volume(&self) -> Int
}

// A *generic* interface: it carries a type parameter and works both as a bound
// (`where c: Container<a>`) and as a value type (`Container<Int>`).
interface Container<a> {
    fn get(&self) -> a
}

// Unrelated types. None names an interface, yet each satisfies the ones whose
// methods it covers — purely by structure. (ADT methods lower to value receivers,
// so an ADT value flows wherever its method set fits.)
type Square = MkSquare(Int)
type Disk = MkDisk(Int)
type Cube = MkCube(Int)
type Wrapped = MkWrapped(Int)

impl Square {
    fn area(&self) -> Int { match self { .MkSquare(s) -> s * s } }
}

impl Disk {
    fn area(&self) -> Int { match self { .MkDisk(r) -> 3 * r * r } }
}

// Cube covers both `area` and `volume`, so it satisfies `Solid` (and `Area`).
impl Cube {
    fn area(&self) -> Int { match self { .MkCube(s) -> 6 * s * s } }
    fn volume(&self) -> Int { match self { .MkCube(s) -> s * s * s } }
}

impl Wrapped {
    fn get(&self) -> Int { match self { .MkWrapped(v) -> v } }
}

// Static dispatch: a type variable bounded by an interface is monomorphized via
// Go generics; `x.area()` resolves through the bound.
fn padded_area(x: t) -> Int where t: Area {
    x.area() + 1
}

// Dynamic dispatch: a value *of* interface type is boxed and resolved at runtime,
// so a heterogeneous collection of different concrete types works.
fn count_big(xs: Slice<Area>, threshold: Int) -> Int {
    xs |> slice::filter(|x| x.area() > threshold) |> slice::len
}

// An embedded interface as a value type: every `Solid` is also an `Area`, so both
// `volume` (its own) and `area` (embedded) are callable.
fn density(s: Solid) -> Int {
    s.volume() / s.area()
}

// A generic interface as a bound — `a` is solved to the concrete element type at
// the call site (static dispatch).
fn unwrap(c: t) -> a where t: Container<a> {
    c.get()
}

// The same generic interface as a value type (dynamic dispatch).
fn unwrap_dyn(c: Container<Int>) -> Int {
    c.get()
}

fn main() -> Unit {
    // Static dispatch over two different concrete types satisfying `Area`.
    print_int(padded_area(Square::MkSquare(4))); // 17
    print_int(padded_area(Disk::MkDisk(2)));     // 13

    // Dynamic dispatch over a heterogeneous Slice<Area> (Square and Disk together).
    let shapes: Slice<Area> = [Square::MkSquare(2), Disk::MkDisk(3), Square::MkSquare(5)];
    print_int(count_big(shapes, 10)); // 2  (Disk=27 and Square(5)=25 exceed 10)

    // Embedding: a Cube is a Solid (own `volume` + embedded `area`).
    print_int(density(Cube::MkCube(6))); // volume 216 / area 216 = 1

    // Generic interface, both roles.
    print_int(unwrap(Wrapped::MkWrapped(99)));    // 99 (static bound)
    print_int(unwrap_dyn(Wrapped::MkWrapped(7))) // 7  (dynamic, boxed)
}
