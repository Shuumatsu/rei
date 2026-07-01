// render.rei — turn a built go/ast node into gofmt-clean Go source.
//
// Two go/format passes: format.Node prints the AST (positions are token::noPos, so
// a fresh FileSet suffices), then format.Source normalizes the bytes to be
// byte-for-byte gofmt-clean (format.Node alone leaves e.g. a single result
// parenthesized) — DYNAMICS.md §7.
import "go/ast"
import "go/token"
import "go/format"
import "bytes"

fn unreachable_fset() -> &token::FileSet { unreachable_fset() }
fn unreachable_buf() -> &bytes::Buffer { unreachable_buf() }

pub fn render(node: Dynamic) -> String {
    let fset = match token::newFileSet() {
        .Some(f) -> f,
        .None -> unreachable_fset()
    };
    let buf = match bytes::newBufferString("") {
        .Some(b) -> b,
        .None -> unreachable_buf()
    };
    let _ = format::node(buf, fset, node);
    gofmt(buf.bytes(), buf)
}

// gofmt normalizes printed Go bytes to canonical gofmt form. On the (unexpected)
// error path it falls back to the un-normalized print.
fn gofmt(src: Slice<Byte>, fallback: &bytes::Buffer) -> String {
    let (formatted, err) = format::source(src);
    match err {
        .Some(_) -> fallback.string(),
        .None -> match bytes::newBuffer(formatted) {
            .Some(b) -> b.string(),
            .None -> fallback.string()
        }
    }
}
