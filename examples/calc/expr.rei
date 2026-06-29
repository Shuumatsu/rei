// expr — the calculator's data module.
//
// A recursive sum type for arithmetic expressions, plus `pub` smart constructors so
// sibling modules build values without naming the variants. The type and the
// constructors cross the module boundary (each module compiles to its own Go
// package); see eval.rei for the evaluator and main.rei for the driver.
pub type Expr =
    | Num(Int)
    | Add(Expr, Expr)
    | Mul(Expr, Expr)
    | Div(Expr, Expr)

pub fn num(n: Int) -> Expr {
    Expr::Num(n)
}

pub fn add(l: Expr, r: Expr) -> Expr {
    Expr::Add(l, r)
}

pub fn mul(l: Expr, r: Expr) -> Expr {
    Expr::Mul(l, r)
}

pub fn div(l: Expr, r: Expr) -> Expr {
    Expr::Div(l, r)
}
