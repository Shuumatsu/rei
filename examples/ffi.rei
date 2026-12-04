// Foreign function interface — calling Go (FFI.md).
//
// `import "pkg"` loads a Go package and surfaces every export with a deterministic
// type mapping; a Go export's leading capital is lowercased (`Itoa` -> `itoa`).
// The boundary's only transform is nil-safety: a Go `*T` becomes `Option<&T>`, a
// Go `error` becomes `Option<Error>`, and a `(T, error)` becomes the *tuple*
// `(T, Option<Error>)` (never auto-folded — Go may return a value AND an error).
// The standard library folds those shapes into `Result`/`Option` explicitly
// (`result.from_go`). Variadic Go functions are a call-site feature.
//
// Run it:  rei run examples/ffi.rei

import "strconv"
import "strings"
import "fmt"
import "sync"

// `strconv.atoi` is Go's `func Atoi(string) (int, error)`. The FFI surfaces it as
// `(Int, Option<Error>)`; `result.from_go` folds that value-XOR-error tuple into a
// `Result`, so `use`/`result.try` can chain it (see option_result.rei).
fn parse_and_sum(a: String, b: String) -> Result<Int, Error> {
    use x <- result::try(result::from_go(strconv::atoi(a)));
    use y <- result::try(result::from_go(strconv::atoi(b)));
    Ok(x + y)
}

fn main() -> Unit {
    // Direct Go calls. `strconv.itoa` returns a plain String; `strings.toUpper`,
    // `strings.repeat`, and `strings.join` are ordinary string helpers (rei has no
    // `+` on String, so join/concatenate through the `strings` package).
    let n = strconv::itoa(7);
    let shout = strings::toUpper("rei") |> strings::repeat(2);
    let csv = strings::join(["a", "b", "c"], ",");
    debug::printf("itoa={} shout={} csv={}\n", n, shout, csv);

    // The folded (Int, error) path: success and failure.
    match parse_and_sum("20", "22") {
        .Ok(total) -> debug::printf("parsed sum={}\n", total), // 42
        .Err(_) -> debug::printf("parse failed\n")
    };
    match parse_and_sum("20", "oops") {
        .Ok(total) -> debug::printf("sum={}\n", total),
        .Err(_) -> debug::printf("second arg did not parse\n")
    };

    // Variadic Go calls: `fmt.println`/`fmt.printf` take zero or more trailing args,
    // each coerced to `Dynamic`, emitted directly into the native Go call. They
    // return `(Int, Option<Error>)`, so discard the result with `let _`.
    let _ = fmt::println("mixed types:", 1, true, "ok");
    let _ = fmt::printf("formatted: n=%d s=%s\n", 7, "hi");

    // Go callbacks: a rei function or closure passes where Go expects `func()`,
    // and a `func()` returned from Go is an ordinary `fn() -> Unit`.
    let mut once = sync::Once {};
    once.do(|| debug::printf("once.do ran\n"));
    once.do(|| debug::printf("never printed\n"));
    let greet = sync::onceFunc(|| debug::printf("greet ran once\n"));
    greet();
    greet();
}
