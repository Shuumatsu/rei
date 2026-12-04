import "strconv"
import "strings"

fn count_hashes(bs: Slice<Byte>, idx: Int) -> Int {
    if idx < slice::len(bs) && bs[idx] == '#' {
        1 + count_hashes(bs, idx + 1)
    } else {
        0
    }
}

fn find_brace_end(bs: Slice<Byte>, j: Int) -> Int {
    if j >= slice::len(bs) || bs[j] == '}' {
        j
    } else {
        find_brace_end(bs, j + 1)
    }
}

fn encode_utf8(cp: Int) -> Slice<Byte> {
    let b = string::int_to_byte;
    if cp < 0 || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) {
        [b(0xEF), b(0xBF), b(0xBD)]
    } else if cp <= 0x7F {
        [b(cp)]
    } else if cp <= 0x7FF {
        [b(0xC0 | (cp >> 6)), b(0x80 | (cp & 0x3F))]
    } else if cp <= 0xFFFF {
        [b(0xE0 | (cp >> 12)), b(0x80 | ((cp >> 6) & 0x3F)), b(0x80 | (cp & 0x3F))]
    } else {
        [
            b(0xF0 | (cp >> 18)),
            b(0x80 | ((cp >> 12) & 0x3F)),
            b(0x80 | ((cp >> 6) & 0x3F)),
            b(0x80 | (cp & 0x3F))
        ]
    }
}

fn parse_hex_digits(bs: Slice<Byte>, i: Int, acc: Int) -> Option<Int> {
    if i >= slice::len(bs) {
        Some(acc)
    } else {
        let c = bs[i];
        let digit = if c >= '0' && c <= '9' {
            Some(string::byte_to_int(c) - 48)
        } else if c >= 'a' && c <= 'f' {
            Some(string::byte_to_int(c) - 87)
        } else if c >= 'A' && c <= 'F' {
            Some(string::byte_to_int(c) - 55)
        } else {
            None
        };
        match digit {
            .Some(d) -> parse_hex_digits(bs, i + 1, acc * 16 + d),
            .None -> None
        }
    }
}

fn decode_escapes_from(bs: Slice<Byte>, i: Int, acc: Slice<Byte>) -> Slice<Byte> {
    if i >= slice::len(bs) {
        acc
    } else if bs[i] != '\\' {
        decode_escapes_from(bs, i + 1, slice::append(acc, bs[i]))
    } else if i + 1 >= slice::len(bs) {
        acc
    } else {
        let esc = bs[i + 1];
        if esc == 'n' {
            decode_escapes_from(bs, i + 2, slice::append(acc, '\n'))
        } else if esc == 't' {
            decode_escapes_from(bs, i + 2, slice::append(acc, '\t'))
        } else if esc == 'r' {
            decode_escapes_from(bs, i + 2, slice::append(acc, '\r'))
        } else if esc == '0' {
            decode_escapes_from(bs, i + 2, slice::append(acc, string::int_to_byte(0)))
        } else if esc == 'u' && i + 2 < slice::len(bs) && bs[i + 2] == '{' {
            let close = find_brace_end(bs, i + 3);
            let hex_slice = bs[i + 3..close];
            let next_acc = if slice::len(hex_slice) > 0 {
                match parse_hex_digits(hex_slice, 0, 0) {
                    .Some(cp) -> slice::concat(acc, encode_utf8(cp)),
                    .None -> acc
                }
            } else {
                acc
            };
            decode_escapes_from(bs, close + 1, next_acc)
        } else {
            decode_escapes_from(bs, i + 2, slice::append(acc, esc))
        }
    }
}

pub fn decode(lit: String) -> String {
    let bs = string::as_bytes(lit);
    let n = slice::len(bs);
    if n < 2 {
        ""
    } else if strings::hasPrefix(lit, "r") {
        let hashes = count_hashes(bs, 1);
        string::from_bytes(bs[2 + hashes..n - 1 - hashes])
    } else {
        string::from_bytes(decode_escapes_from(bs[1..n - 1], 0, slice::empty()))
    }
}

pub fn decode_byte(lit: String) -> Option<Byte> {
    let bs = string::as_bytes(lit);
    let n = slice::len(bs);
    if n < 2 {
        None
    } else {
        let decoded = decode_escapes_from(bs[1..n - 1], 0, slice::empty());
        if slice::len(decoded) == 1 {
            Some(decoded[0])
        } else {
            None
        }
    }
}

fn split_segments(bs: Slice<Byte>, i: Int, cur: Slice<Byte>, segs: Slice<String>) -> Slice<String> {
    let n = slice::len(bs);
    if i >= n {
        slice::append(segs, string::from_bytes(cur))
    } else if bs[i] == '{' {
        if i + 1 < n && bs[i + 1] == '{' {
            split_segments(bs, i + 2, slice::append(cur, '{'), segs)
        } else if i + 1 < n && bs[i + 1] == '}' {
            split_segments(bs, i + 2, slice::empty(), slice::append(segs, string::from_bytes(cur)))
        } else {
            split_segments(bs, i + 1, slice::append(cur, '{'), segs)
        }
    } else if bs[i] == '}' {
        if i + 1 < n && bs[i + 1] == '}' {
            split_segments(bs, i + 2, slice::append(cur, '}'), segs)
        } else {
            split_segments(bs, i + 1, slice::append(cur, '}'), segs)
        }
    } else {
        split_segments(bs, i + 1, slice::append(cur, bs[i]), segs)
    }
}

pub fn format_segments(lit: String) -> Slice<String> {
    let decoded = decode(lit);
    split_segments(string::as_bytes(decoded), 0, slice::empty(), slice::empty())
}
