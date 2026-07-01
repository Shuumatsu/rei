// Literals and comments — the lexical layer (GRAMMAR.md §2, §5).
//
// Every primitive literal form rei recognizes, plus the three comment kinds.
// This file is about *spelling* values; the operators that combine them live in
// operators.rei.
//
// Run it:  rei run examples/literals.rei

/// A doc comment (`///`) attaches to the declaration that follows it; the parser
/// keeps it with `answer`. Plain `//` line comments and `/* … */` block comments
/// are trivia. Block comments /* nest /* like this */ correctly */ to the end.
fn answer() -> Int {
    42
}

fn main() -> Unit {
    // Integer literals: decimal, hex, octal, binary. `_` is a digit separator and
    // may appear anywhere between digits. All four bases denote the same Int type.
    let dec = 1_000_000;
    let hex = 0xFF;        // 255
    let oct = 0o17;        // 15
    let bin = 0b1010;      // 10
    debug::printf("ints: {} {} {} {}\n", dec, hex, oct, bin);

    // Float literals: a fractional part, a scientific exponent, or both.
    let pi = 3.14159;
    let big = 6.022e23;
    let small = 1.6e-19;
    debug::printf("floats: {} {} {}\n", pi, big, small);

    // Byte literals are single-quoted; a Byte is one 8-bit value, distinct from a
    // 1-character String. Escapes (\n, \t, \\, \') are allowed inside.
    let letter: Byte = 'A';      // 65
    let newline: Byte = '\n';    // 10
    debug::printf("bytes: {} {}\n", letter, newline);

    // String literals carry C-style escapes: \n (newline), \t (tab), \\ and \".
    let escaped = "tab\there,\nnewline, and a quote=\"";
    print_string(escaped);

    // Raw strings (r"…" or r#"…"#) take no escapes — a backslash is literal. The
    // r#"…"# form lets the body contain a bare `"`.
    let path = r"C:\rei\bin";
    let quoted = r#"he said "hi""#;
    print_string(path);
    print_string(quoted);

    // Bool and Unit. `()` is the Unit value — the result of an expression evaluated
    // only for effect, and the return type of `main`.
    let yes: Bool = true;
    let nothing: Unit = ();
    debug::printf("bool={} unit={}\n", yes, nothing);

    print_int(answer())
}
