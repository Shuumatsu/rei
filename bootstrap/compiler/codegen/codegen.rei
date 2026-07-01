// codegen.rei — the module's entry point: rei core IR → gofmt-clean Go source.
// It is the composition of the two halves — lower the core Module to a go/ast
// (lower.rei), then render that with go/format (render.rei).
import "rei.bootstrap/compiler/core" as core

pub fn compile(pkg: String, m: core::Module) -> String {
    render::render(lower::lower_module(pkg, m))
}
