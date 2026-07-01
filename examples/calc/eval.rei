// eval — the calculator's evaluator module.
//
// It folds an `expr.Expr` to an Int, recursing over the imported ADT (matched
// across the module boundary) and short-circuiting division by zero with the
// `use`/result.try monadic flattener (DYNAMICS.md §5). The error type flows back
// in a `Result`; `derive(Show)` lets it render if reported.
pub type EvalError = DivByZero | Overflow derive(Show)

pub fn eval(e: expr::Expr) -> Result<Int, EvalError> {
    match e {
        .Num(n) -> Ok(n),
        .Add(l, r) -> binop(l, r, |x, y| x + y),
        .Mul(l, r) -> binop(l, r, |x, y| x * y),
        .Div(l, r) -> {
            // `use` binds the Ok value of each sub-evaluation, or returns its Err
            // early — so the zero check runs only when both operands succeed.
            use x <- result::try(eval(l));
            use y <- result::try(eval(r));
            if y == 0 { Err(EvalError::DivByZero) } else { Ok(x / y) }
        }
    }
}

// binop evaluates both operands (propagating any error via `use`) and combines
// them with `f`. The combining function is a plain closure argument.
fn binop(l: expr::Expr, r: expr::Expr, f: fn(Int, Int) -> Int) -> Result<Int, EvalError> {
    use x <- result::try(eval(l));
    use y <- result::try(eval(r));
    Ok(f(x, y))
}
