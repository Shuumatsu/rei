// Methods (GRAMMAR.md §9.1; STATICS.md §7, §10; DYNAMICS.md §3).
//
// `impl D { … }` adds methods to a record or sum type `D` declared in the same
// module. A method's first parameter is a receiver: `self` (by value), `&self`
// (shared read), or `&mut self` (read-write — requires a `mut` receiver place).
// Methods are called with `.` and dispatch statically on the receiver's type; the
// `&`/`&mut`/`*` is inserted automatically. A method takes no `where` clause.
//
// Run it:  rei run examples/methods.rei

type Counter = { value: Int, step: Int }

impl Counter {
    // An *associated function* has no receiver — it is called on the type itself,
    // `Counter.start(…)`, not on a value. It is the idiomatic named constructor.
    fn start(step: Int) -> Counter {
        Counter { value: 0, step }
    }

    // `&self`: reads the receiver, does not modify it.
    fn get(&self) -> Int {
        self.value
    }

    // `&mut self`: mutates the receiver in place. The caller's binding must be `mut`.
    fn advance(&mut self) -> Unit {
        self.value += self.step;
    }

    // Methods may call other methods on `self`.
    fn advance_by(&mut self, times: Int) -> Unit {
        if times > 0 {
            self.advance();
            self.advance_by(times - 1)
        }
    }
}

// Methods work on sum types too. Here `self` is taken by value.
type Light = Off | On

impl Light {
    fn toggled(self) -> Light {
        match self {
            .Off -> Light::On,
            .On -> Light::Off
        }
    }

    fn is_on(&self) -> Bool {
        match self {
            .On -> true,
            .Off -> false
        }
    }
}

fn main() -> Unit {
    // Build with the associated function, then call methods on the value. A `mut`
    // binding lets us call `&mut self` methods; rei inserts the `&mut`.
    let mut c = Counter::start(5);
    c.advance();        // value 5
    c.advance_by(3);    // value 20
    debug::printf("counter={}\n", c.get());

    // Method on a sum type; `toggled` returns a fresh value.
    let start = Light::Off;
    let flipped = start.toggled();
    debug::printf("start on={} flipped on={}\n", start.is_on(), flipped.is_on());

    // Uniform function call: a method can also be called *on the type*, passing the
    // receiver as the first argument. `Counter.get(c)` is exactly `c.get()`; this
    // unifies methods with associated functions (`Counter.start(5)`), differing only
    // in whether the member takes a receiver.
    debug::printf("c.get()={} == Counter.get(c)={}\n", c.get(), Counter::get(c))
}
