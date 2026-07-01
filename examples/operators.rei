// Operators and precedence (GRAMMAR.md §6, §8).
//
// Every operator rei has, grouped by kind, with the precedence notes that matter
// in practice. Arithmetic is numeric-only (there is no `+` on String — join with
// `strings.join`, see ffi.rei).
//
// Run it:  rei run examples/operators.rei

fn inc(n: Int) -> Int { n + 1 }

fn dbl(n: Int) -> Int { n * 2 }

fn main() -> Unit {
    // Arithmetic: + - * / %  (left-associative; * / % bind tighter than + -).
    // 2 + 3 * 4 is 14, not 20.
    debug::printf("arith: {} {} {} {} {}\n", 2 + 3 * 4, 10 - 4, 6 * 7, 20 / 6, 20 % 6);

    // Unary minus and logical not.
    let neg = -5;
    let notT = !true;
    debug::printf("unary: {} {}\n", neg, notT);

    // Comparison: == != < > <= >=. Comparison does NOT chain — `1 < 2 < 3` is a
    // static error; parenthesize sub-comparisons and combine with && / ||.
    let ordered = (1 < 2) && (2 <= 2) && (3 > 2) && (5 >= 5) && (1 != 2) && (4 == 4);
    debug::printf("compare-all-true: {}\n", ordered);

    // Logical && and || short-circuit; || binds looser than &&.
    // `a && b || c` parses as `(a && b) || c`.
    let logic = (true && false) || true;
    debug::printf("logic: {}\n", logic);

    // Bitwise on integers: & (and), | (or), ^ (xor), << >> (shifts). Precedence,
    // tightest first: << >>, then &, then ^, then |.
    let band = 0b1100 & 0b1010;   // 0b1000 = 8
    let bor = 0b1100 | 0b1010;    // 0b1110 = 14
    let bxor = 0b1100 ^ 0b1010;   // 0b0110 = 6
    let shl = 1 << 4;             // 16
    let shr = 64 >> 2;            // 16
    debug::printf("bitwise: {} {} {} {} {}\n", band, bor, bxor, shl, shr);

    // Parentheses override precedence; grouping is just `( expr )`.
    let grouped = (2 + 3) * 4;    // 20

    // `$` is low-precedence, right-associative function application: `f $ x` is
    // `f(x)`. It binds looser than every other operator, so `inc $ 2 + 3` is
    // `inc(2 + 3)` (the whole RHS is one argument), and `inc $ dbl $ 5` is
    // `inc(dbl(5))`. Use it to drop the parentheses around a whole argument.
    debug::printf("dollar: {} {}\n", inc $ 2 + 3, inc $ dbl $ 5);  // 6, 11

    print_int(grouped)
}
