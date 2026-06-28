// A three-module calculator, exercising the module system end to end:
//   • expr — a recursive `pub` ADT with smart constructors;
//   • eval — recurses over the imported ADT, matching it across the boundary and
//            short-circuiting errors with `use`/result.try;
//   • main — builds expressions with expr's constructors and reports results.
//
// Run the whole project by directory:
//
//   rei run examples/calc
import "expr"
import "eval" as ev // `import … as` binds the module under a local alias

// report runs the evaluator and collapses the Result to a plain Int (-1 on error)
// for output. A real program would render `ev.EvalError` via debug.print.
fn report(e: expr.Expr) -> Int {
    match ev.eval(e) {
        .Ok(v) -> v
        .Err(_) -> 0 - 1
    }
}

fn main() -> Unit {
    // 1 + 2 * 3  =  7
    let ok = expr.add(expr.num(1), expr.mul(expr.num(2), expr.num(3)))
    print_int(report(ok))

    // 20 / (3 - 3)  →  division by zero short-circuits to an Err, reported as -1
    let bad = expr.div(expr.num(20), expr.add(expr.num(3), expr.mul(expr.num(3), expr.num(-1))))
    print_int(report(bad))

    // a deeper tree: (2 * 3) + (8 / 2)  =  10
    let deep = expr.add(expr.mul(expr.num(2), expr.num(3)), expr.div(expr.num(8), expr.num(2)))
    print_int(report(deep))
}
