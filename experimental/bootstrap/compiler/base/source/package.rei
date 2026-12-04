pub type File = {
    name: String,
    src: String,
    bytes: Slice<Byte>,
    line_starts: Slice<Int>
}

fn collect_line_starts(bs: Slice<Byte>, i: Int, acc: Slice<Int>) -> Slice<Int> {
    if i >= slice::len(bs) {
        acc
    } else if bs[i] == '\n' {
        collect_line_starts(bs, i + 1, slice::append(acc, i + 1))
    } else {
        collect_line_starts(bs, i + 1, acc)
    }
}

pub fn new_file(name: String, src: String) -> File {
    let bytes = string::as_bytes(src);
    let line_starts = collect_line_starts(bytes, 0, [0]);
    File { name, src, bytes, line_starts }
}

pub fn lines(f: File) -> Int {
    slice::len(f.line_starts)
}

pub fn line_text(f: File, line: Int) -> String {
    let n = slice::len(f.line_starts);
    if line < 1 || line > n {
        ""
    } else {
        let start = f.line_starts[line - 1];
        let raw_end = if line < n { f.line_starts[line] - 1 } else { slice::len(f.bytes) };
        let end = if raw_end > start && f.bytes[raw_end - 1] == '\r' {
            raw_end - 1
        } else {
            raw_end
        };
        string::from_bytes(f.bytes[start..end])
    }
}

fn search_line(starts: Slice<Int>, lo: Int, hi: Int, offset: Int) -> Int {
    if lo >= hi {
        lo - 1
    } else {
        let mid = lo + (hi - lo) / 2;
        if starts[mid] > offset {
            search_line(starts, lo, mid, offset)
        } else {
            search_line(starts, mid + 1, hi, offset)
        }
    }
}

pub fn position(f: File, raw_offset: Int) -> (Int, Int) {
    let offset = if raw_offset < 0 { 0 } else { raw_offset };
    let idx = search_line(f.line_starts, 0, slice::len(f.line_starts), offset);
    let i = if idx < 0 { 0 } else { idx };
    (i + 1, offset - f.line_starts[i] + 1)
}
