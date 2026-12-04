fn count(n: Int, acc: Int) -> Int {
    if n == 0 { acc } else { count(n - 1, acc + 1) }
}

fn collect(i: Int, acc: Slice<fn() -> Int>) -> Slice<fn() -> Int> {
    if i >= 3 {
        acc
    } else {
        collect(i + 1, slice::append(acc, || i))
    }
}

fn swap(a: Int, b: Int, n: Int) -> Int {
    if n == 0 { a * 10 + b } else { swap(b, a, n - 1) }
}

fn unused(n: Int, ignored: Int) -> Int {
    if n == 0 { 0 } else { unused(n - 1, n) }
}

fn shadowed(n: Int, x: Int) -> Int {
    let x = n * 2;
    if n == 0 { x } else { shadowed(n - 1, x) }
}

fn spin(n: Int) -> Unit {
    if n > 0 {
        spin(n - 1)
    }
}

fn last(xs: Slice<a>, fallback: a) -> a {
    match xs {
        [x, ..rest] -> last(rest, x),
        _ -> fallback
    }
}

fn evens(n: Int, found: Int) -> Int {
    match n {
        0 -> found,
        k if k % 2 == 0 -> evens(k - 1, found + 1),
        k -> evens(k - 1, found)
    }
}

fn digits(n: Int, acc: Int) -> Int {
    match n {
        0 -> acc,
        _ -> digits(n / 10, acc + 1)
    }
}

type Counter = { value: Int, step: Int }

impl Counter {
    fn advance_by(&mut self, times: Int) -> Unit {
        if times > 0 {
            self.value += self.step;
            self.advance_by(times - 1)
        }
    }

    fn sum_to(&self, n: Int, acc: Int) -> Int {
        if n == 0 { acc + self.value } else { self.sum_to(n - 1, acc + n) }
    }

    fn drain(self, acc: Int) -> Int {
        if self.value == 0 {
            acc
        } else {
            let rest = Counter { value: self.value - 1, step: self.step };
            rest.drain(acc + self.step)
        }
    }

    fn pass(&mut self, other: &mut Counter, n: Int) -> Unit {
        if n > 0 {
            self.value += 1;
            other.pass(self, n - 1)
        }
    }

    fn peek(&self, other: &Counter, n: Int) -> Int {
        if n == 0 { self.value } else { other.peek(other, n - 1) }
    }
}

type Chain = End | Link(Int, Chain)

impl Chain {
    fn total(&self, acc: Int) -> Int {
        match self {
            .End -> acc,
            .Link(n, rest) -> rest.total(acc + n)
        }
    }

    fn build(n: Int, acc: Chain) -> Chain {
        if n == 0 { acc } else { Chain::build(n - 1, Chain::Link(n, acc)) }
    }
}

fn factorial(n: Int) -> Int {
    if n <= 1 { 1 } else { n * factorial(n - 1) }
}

fn all_positive(xs: Slice<Int>, i: Int) -> Bool {
    i >= slice::len(xs) || (xs[i] > 0 && all_positive(xs, i + 1))
}

fn in_closure(n: Int) -> Int {
    let f = |k: Int| if k == 0 { 0 } else { in_closure(k - 1) };
    f(n)
}

fn in_let(n: Int) -> Int {
    let r = if n == 0 { 0 } else { in_let(n - 1) };
    r
}

fn half(n: Int) -> Result<Int, String> {
    if n % 2 == 0 { Ok(n / 2) } else { Err("odd") }
}

fn halve(n: Int, steps: Int) -> Result<Int, String> {
    if n == 1 {
        Ok(steps)
    } else {
        use h <- result::try(half(n));
        halve(h, steps + 1)
    }
}

fn widen(x: a, n: Int) -> Int {
    if n == 0 { 0 } else { widen(n, n - 1) }
}

fn main() -> Unit {
    let fs = collect(0, []);
    let mut c = Counter { value: 0, step: 2 };
    c.advance_by(3);
    let mut d = Counter { value: 100, step: 1 };
    c.pass(&mut d, 4);
    spin(3);
    let halved = match halve(64, 0) { Ok(v) -> v, Err(_) -> -1 };
    print_int(count(5, 0) + fs[0]() * 100 + fs[1]() * 10 + fs[2]());
    print_int(swap(1, 2, 3) + unused(5, 0) + shadowed(3, 9));
    print_int(last([1, 2, 3], 0) + evens(10, 0) + digits(12345, 0));
    print_int(c.value * 1000 + d.value + c.sum_to(4, 0));
    print_int(Counter { value: 3, step: 5 }.drain(0) + c.peek(&d, 2));
    print_int(Chain::build(4, Chain::End).total(0));
    print_int(factorial(5) + in_closure(3) + in_let(3) + halved + widen("s", 3));
    print_int(if all_positive([1, 2, 3], 0) { 1 } else { 0 })
}
