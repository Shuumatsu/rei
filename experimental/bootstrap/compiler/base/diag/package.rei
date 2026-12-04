import "rei.bootstrap/compiler/base/source"
import "strconv"
import "strings"
import "unicode/utf8"

pub type Severity = Error | Warning | Note derive(Eq)

pub type Diagnostic = {
    pos: Int,
    end: Int,
    severity: Severity,
    msg: String,
    notes: Slice<String>
} derive(Eq)

pub fn err_at(pos: Int, end: Int, msg: String) -> Diagnostic {
    Diagnostic { pos, end, severity: Severity::Error, msg, notes: slice::empty() }
}

pub fn err(pos: Int, msg: String) -> Diagnostic {
    err_at(pos, pos, msg)
}

pub fn warn(pos: Int, msg: String) -> Diagnostic {
    Diagnostic { pos, end: pos, severity: Severity::Warning, msg, notes: slice::empty() }
}

pub fn has_errors(ds: Slice<Diagnostic>) -> Bool {
    slice::len(slice::filter(ds, |d| d.severity == Severity::Error)) > 0
}

fn severity_str(s: Severity) -> String {
    match s {
        .Error -> "error",
        .Warning -> "warning",
        .Note -> "note"
    }
}

fn build_caret_prefix(bs: Slice<Byte>, limit: Int, i: Int, acc: Slice<Byte>) -> String {
    if i >= limit {
        string::from_bytes(acc)
    } else if bs[i] == '\t' {
        build_caret_prefix(bs, limit, i + 1, slice::append(acc, '\t'))
    } else {
        let (_, w) = utf8::decodeRune(bs[i..limit]);
        let step = if w <= 0 { 1 } else { w };
        build_caret_prefix(bs, limit, i + step, slice::append(acc, ' '))
    }
}

fn caret_prefix(line_str: String, raw_byte_col: Int) -> String {
    let bs = string::as_bytes(line_str);
    let clamped = if raw_byte_col < 0 {
        0
    } else if raw_byte_col > slice::len(bs) {
        slice::len(bs)
    } else {
        raw_byte_col
    };
    build_caret_prefix(bs, clamped, 0, slice::empty())
}

fn caret_width(text: String, f: source::File, d: Diagnostic, line: Int, col: Int) -> Int {
    let n = string::len(text);
    let start_byte = if col - 1 < 0 { 0 } else if col - 1 > n { n } else { col - 1 };
    let raw_end = if d.end > d.pos {
        let (end_line, end_col) = source::position(f, d.end);
        if end_line == line {
            end_col - 1
        } else if end_line > line {
            n
        } else {
            start_byte
        }
    } else {
        start_byte
    };
    let end_byte = if raw_end > n { n } else if raw_end < start_byte { start_byte } else { raw_end };
    let sub = string::from_bytes(string::as_bytes(text)[start_byte..end_byte]);
    let w = utf8::runeCountInString(sub);
    if w < 1 { 1 } else { w }
}

pub fn render(f: source::File, d: Diagnostic) -> String {
    let (line, col) = source::position(f, d.pos);
    let text = source::line_text(f, line);
    let gutter = strconv::itoa(line);
    let pad = strings::repeat(" ", string::len(gutter));
    let prefix = caret_prefix(text, col - 1);
    let width = caret_width(text, f, d, line, col);
    let caret = string::concat(prefix, strings::repeat("^", width));
    let header = string::join([
        f.name, ":", gutter, ":", strconv::itoa(col), ": ", severity_str(d.severity), ": ", d.msg, "\n",
        "  ", gutter, " | ", text, "\n",
        "  ", pad, " | ", caret, "\n"
    ], "");
    let notes = slice::map(d.notes, |n| string::concat("  = note: ", string::concat(n, "\n")));
    string::concat(header, string::join(notes, ""))
}

fn insert_sorted(sorted: Slice<Diagnostic>, d: Diagnostic) -> Slice<Diagnostic> {
    let before = slice::filter(sorted, |x| x.pos <= d.pos);
    let after = slice::filter(sorted, |x| x.pos > d.pos);
    slice::concat(slice::append(before, d), after)
}

pub fn render_all(f: source::File, ds: Slice<Diagnostic>) -> String {
    let sorted = slice::fold(ds, slice::empty(), |acc, d| insert_sorted(acc, d));
    string::join(slice::map(sorted, |d| render(f, d)), "")
}
