// doc.rei — a tiny functional pretty-printer.
//
// A `Doc` is an abstract description of a layout; `render` turns it into a
// String, materializing each `Line` as a newline followed by the current
// indentation. Indentation is introduced structurally by `Nest`, never by
// threading a column counter through the producers — so the code that builds
// Go syntax (print.rei) stays declarative.

import "strings"

pub type Doc =
    | Empty
    | Text(String)
    | Line
    | Concat(Slice<Doc>)
    | Nest(Int, Doc)

// --- smart constructors -----------------------------------------------------

pub fn empty() -> Doc { .Empty }
pub fn text(s: String) -> Doc { .Text(s) }
pub fn line() -> Doc { .Line }
pub fn concat(parts: Slice<Doc>) -> Doc { .Concat(parts) }
pub fn nest(n: Int, inner: Doc) -> Doc { .Nest(n, inner) }

// seq is concat for the common two-element case.
pub fn seq(a: Doc, b: Doc) -> Doc { .Concat([a, b]) }

// intersperse joins docs with `sep` between each adjacent pair.
pub fn intersperse(sep: Doc, parts: Slice<Doc>) -> Doc {
    match parts {
        [] -> .Empty
        [head, ..tail] -> if slice::len(tail) == 0 {
            head
        } else {
            .Concat([head, sep, intersperse(sep, tail)])
        }
        // unreachable: [] and [head, ..tail] partition a list (see FINDINGS §1).
        _ -> .Empty
    }
}

// lines stacks docs, one per line (a Line between each adjacent pair).
pub fn lines(parts: Slice<Doc>) -> Doc {
    intersperse(.Line, parts)
}

// comma joins docs with ", " — the universal separator for Go argument,
// field, and type-parameter lists.
pub fn comma(parts: Slice<Doc>) -> Doc {
    intersperse(.Text(", "), parts)
}

// --- rendering --------------------------------------------------------------

// Indentation is measured in tab levels; `nest(1, d)` indents `d` one level.
fn tabs(n: Int) -> String {
    strings::repeat("\t", n)
}

fn render_at(d: Doc, indent: Int) -> String {
    match d {
        .Empty -> ""
        .Text(s) -> s
        .Line -> strings::join(["\n", tabs(indent)], "")
        .Nest(n, inner) -> render_at(inner, indent + n)
        .Concat(parts) -> strings::join(slice::map(parts, |part| render_at(part, indent)), "")
    }
}

pub fn render(d: Doc) -> String {
    render_at(d, 0)
}
