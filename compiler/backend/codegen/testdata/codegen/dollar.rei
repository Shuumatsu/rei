fn inc(x: Int) -> Int { x + 1 }

fn double(x: Int) -> Int { x * 2 }

// `f $ x` is function application: `f(x)`.
fn apply_once(n: Int) -> Int {
    inc $ n
}

// `$` is right-associative: `inc $ double $ n` is `inc(double(n))`.
fn apply_twice(n: Int) -> Int {
    inc $ double $ n
}

// `$` binds looser than every other operator, so the whole RHS is one argument.
pub fn with_expr(a: Int, b: Int) -> Int {
    double $ a + b
}
