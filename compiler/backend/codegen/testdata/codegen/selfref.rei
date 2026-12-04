type P = { x: Int }

fn get(p: &P) -> Int { p.x }

impl P {
    fn via_fn(&self) -> Int { get(self) }

    fn copy(&self) -> P { *self }

    fn alias(&self) -> Int {
        let s = self;
        s.x + get(s)
    }

    fn later(&self) -> fn() -> Int { || get(self) + self.x }

    fn twice(&self) -> Int { self.via_fn() + self.x }
}

type Node = { val: Int }

impl Node {
    fn walk(&self, other: &Node, n: Int) -> Int {
        if n == 0 { self.val } else { other.walk(self, n - 1) }
    }

    fn alias(&self, n: Int) -> Int {
        let s = self;
        if n == 0 { s.val } else { s.alias(n - 1) }
    }
}

fn main() -> Unit {
    let p = P { x: 7 };
    print_int(p.via_fn());
    print_int(p.copy().x);
    print_int(p.alias());
    print_int(p.later()());
    print_int(p.twice());
    let a = Node { val: 1 };
    let b = Node { val: 2 };
    print_int(a.walk(&b, 3));
    print_int(a.walk(&b, 100000000));
    print_int(a.alias(2))
}
