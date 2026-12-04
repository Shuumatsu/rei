// main.rei — the test runner. `rei run bootstrap/compiler/codegen` compiles this
// package to Go, builds it, and runs main, which executes the rei unit suite and
// prints the emitted Go for the Shape sample as a demonstration.
import "fmt"
import "os"

fn main() -> Unit {
    // Demonstration: compile the Shape sample core::Module to Go.
    let _ = fmt::println("// --- generated from the Shape sample core::Module ---");
    let _ = fmt::println(codegen::compile("shapes", tests::sample_shapes()));

    // Unit suite.
    let report = tests::run_all();
    if report == "" {
        let _ = fmt::println("ok — all rei codegen tests passed");
        ()
    } else {
        let _ = fmt::println(report);
        os::exit(1)
    }
}
