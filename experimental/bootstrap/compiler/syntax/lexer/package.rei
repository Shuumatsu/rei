import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/syntax/strlit"
import "rei.bootstrap/compiler/syntax/token"
import "fmt"
import "strconv"
import "strings"
import "unicode/utf8"

pub type LexOutput = {
    tokens: Slice<token::Token>,
    comments: Slice<token::Comment>,
    diags: Slice<diag::Diagnostic>
}

fn is_digit(c: Byte) -> Bool { c >= '0' && c <= '9' }
fn is_octal(c: Byte) -> Bool { c >= '0' && c <= '7' }
fn is_binary(c: Byte) -> Bool { c == '0' || c == '1' }
fn is_hex(c: Byte) -> Bool {
    is_digit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
fn is_ident_start(c: Byte) -> Bool {
    c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
fn is_ident_part(c: Byte) -> Bool {
    is_ident_start(c) || is_digit(c)
}

fn byte_at(bs: Slice<Byte>, i: Int) -> Byte {
    if i < slice::len(bs) { bs[i] } else { string::int_to_byte(0) }
}

fn slice_str(bs: Slice<Byte>, lo: Int, hi: Int) -> String {
    let n = slice::len(bs);
    let end = if hi > n { n } else { hi };
    string::from_bytes(bs[lo..end])
}

fn skip_line_comment(bs: Slice<Byte>, i: Int) -> Int {
    if i >= slice::len(bs) || bs[i] == '\n' {
        i
    } else {
        skip_line_comment(bs, i + 1)
    }
}

fn skip_block_comment(bs: Slice<Byte>, i: Int, depth: Int) -> (Int, Bool) {
    if depth == 0 {
        (i, true)
    } else if i >= slice::len(bs) {
        (i, false)
    } else if bs[i] == '/' && byte_at(bs, i + 1) == '*' {
        skip_block_comment(bs, i + 2, depth + 1)
    } else if bs[i] == '*' && byte_at(bs, i + 1) == '/' {
        skip_block_comment(bs, i + 2, depth - 1)
    } else {
        skip_block_comment(bs, i + 1, depth)
    }
}

fn skip_trivia(
    bs: Slice<Byte>,
    i: Int,
    comments: Slice<token::Comment>,
    diags: Slice<diag::Diagnostic>
) -> (Int, Slice<token::Comment>, Slice<diag::Diagnostic>) {
    if i >= slice::len(bs) {
        (i, comments, diags)
    } else {
        let c = bs[i];
        if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
            skip_trivia(bs, i + 1, comments, diags)
        } else if c == '/' && byte_at(bs, i + 1) == '/' {
            let end = skip_line_comment(bs, i);
            let comm = token::Comment { text: slice_str(bs, i, end), pos: i, end };
            skip_trivia(bs, end, slice::append(comments, comm), diags)
        } else if c == '/' && byte_at(bs, i + 1) == '*' {
            let (end, closed) = skip_block_comment(bs, i + 2, 1);
            let comm = token::Comment { text: slice_str(bs, i, end), pos: i, end };
            let next_diags = if closed {
                diags
            } else {
                slice::append(diags, diag::err_at(i, end, "unterminated block comment"))
            };
            skip_trivia(bs, end, slice::append(comments, comm), next_diags)
        } else {
            (i, comments, diags)
        }
    }
}

fn scan_while(bs: Slice<Byte>, i: Int, pred: fn(Byte) -> Bool) -> Int {
    if i < slice::len(bs) && pred(bs[i]) {
        scan_while(bs, i + 1, pred)
    } else {
        i
    }
}

fn check_digits_from(
    bs: Slice<Byte>,
    i: Int,
    saw_digit: Bool,
    valid: fn(Byte) -> Bool,
    radix: String,
    start: Int,
    end: Int
) -> Option<diag::Diagnostic> {
    let n = slice::len(bs);
    if i >= n {
        if saw_digit {
            None
        } else {
            Some(diag::err_at(start, end, string::concat(radix, " literal has no digits")))
        }
    } else {
        let c = bs[i];
        if c == '_' {
            if i == 0 || i == n - 1 || bs[i - 1] == '_' {
                Some(diag::err_at(start, end, "'_' may appear only between digits in a numeric literal"))
            } else {
                check_digits_from(bs, i + 1, saw_digit, valid, radix, start, end)
            }
        } else if !valid(c) {
            let ch = strconv::quote(string::from_bytes([c]));
            Some(diag::err_at(start, end, string::join(["invalid digit ", ch, " in a ", radix, " literal"], "")))
        } else {
            check_digits_from(bs, i + 1, true, valid, radix, start, end)
        }
    }
}

fn check_digits(body: String, valid: fn(Byte) -> Bool, radix: String, start: Int, end: Int) -> Option<diag::Diagnostic> {
    if body == "" {
        Some(diag::err_at(start, end, string::concat(radix, " literal has no digits")))
    } else {
        check_digits_from(string::as_bytes(body), 0, false, valid, radix, start, end)
    }
}

fn validate_float(lit: String, start: Int, end: Int) -> Option<diag::Diagnostic> {
    let exp_idx = strings::indexAny(lit, "eE");
    let (mantissa, exp_err) = if exp_idx >= 0 {
        let m = slice_str(string::as_bytes(lit), 0, exp_idx);
        let raw_exp = slice_str(string::as_bytes(lit), exp_idx + 1, string::len(lit));
        let exp = if string::len(raw_exp) > 0 && (byte_at(string::as_bytes(raw_exp), 0) == '+' || byte_at(string::as_bytes(raw_exp), 0) == '-') {
            slice_str(string::as_bytes(raw_exp), 1, string::len(raw_exp))
        } else {
            raw_exp
        };
        let err = if exp == "" {
            Some(diag::err_at(start, end, "missing digits in the exponent of a float literal"))
        } else {
            check_digits(exp, is_digit, "decimal", start, end)
        };
        (m, err)
    } else {
        (lit, None)
    };
    match exp_err {
        .Some(d) -> Some(d),
        .None -> {
            let dot = strings::indexByte(mantissa, '.');
            if dot >= 0 {
                let left = slice_str(string::as_bytes(mantissa), 0, dot);
                let right = slice_str(string::as_bytes(mantissa), dot + 1, string::len(mantissa));
                match check_digits(left, is_digit, "decimal", start, end) {
                    .Some(d) -> Some(d),
                    .None -> check_digits(right, is_digit, "decimal", start, end)
                }
            } else {
                check_digits(mantissa, is_digit, "decimal", start, end)
            }
        }
    }
}

fn validate_number(kind: token::Kind, lit: String, start: Int, end: Int) -> Option<diag::Diagnostic> {
    if kind == token::Kind::FloatLit {
        validate_float(lit, start, end)
    } else {
        let bs = string::as_bytes(lit);
        if slice::len(bs) >= 2 && bs[0] == '0' {
            let p = bs[1];
            if p == 'x' || p == 'X' {
                check_digits(string::from_bytes(bs[2..]), is_hex, "hexadecimal", start, end)
            } else if p == 'o' || p == 'O' {
                check_digits(string::from_bytes(bs[2..]), is_octal, "octal", start, end)
            } else if p == 'b' || p == 'B' {
                check_digits(string::from_bytes(bs[2..]), is_binary, "binary", start, end)
            } else {
                Some(diag::err_at(start, end, string::concat("leading zeros are not allowed in a decimal integer literal; write 0o", string::concat(string::from_bytes(bs[1..]), " for octal"))))
            }
        } else {
            check_digits(lit, is_digit, "decimal", start, end)
        }
    }
}

fn scan_number(bs: Slice<Byte>, start: Int) -> (token::Token, Option<diag::Diagnostic>) {
    let c0 = bs[start];
    let c1 = byte_at(bs, start + 1);
    let (kind, end) = if c0 == '0' && (c1 == 'x' || c1 == 'X' || c1 == 'o' || c1 == 'O' || c1 == 'b' || c1 == 'B') {
        (token::Kind::IntLit, scan_while(bs, start + 2, |c| is_hex(c) || c == '_'))
    } else {
        let after_int = scan_while(bs, start, |c| is_digit(c) || c == '_');
        let (k1, after_frac) = if byte_at(bs, after_int) == '.' && is_digit(byte_at(bs, after_int + 1)) {
            (token::Kind::FloatLit, scan_while(bs, after_int + 1, |c| is_digit(c) || c == '_'))
        } else {
            (token::Kind::IntLit, after_int)
        };
        let ce = byte_at(bs, after_frac);
        if ce == 'e' || ce == 'E' {
            let cs = byte_at(bs, after_frac + 1);
            let exp_start = if cs == '+' || cs == '-' { after_frac + 2 } else { after_frac + 1 };
            (token::Kind::FloatLit, scan_while(bs, exp_start, |c| is_digit(c) || c == '_'))
        } else {
            (k1, after_frac)
        }
    };
    let lit = slice_str(bs, start, end);
    let err = validate_number(kind, lit, start, end);
    (token::Token { kind, lit, pos: start, end }, err)
}

fn scan_quoted_end(bs: Slice<Byte>, i: Int, quote: Byte) -> (Int, Bool) {
    if i >= slice::len(bs) {
        (i, false)
    } else if bs[i] == quote {
        (i + 1, true)
    } else if bs[i] == '\n' {
        (i, false)
    } else if bs[i] == '\\' {
        let step = if i + 1 < slice::len(bs) { i + 2 } else { i + 1 };
        scan_quoted_end(bs, step, quote)
    } else {
        scan_quoted_end(bs, i + 1, quote)
    }
}

fn scan_raw_closer(bs: Slice<Byte>, i: Int, closer: String) -> Option<Int> {
    if i >= slice::len(bs) {
        None
    } else if bs[i] == '"' && strings::hasPrefix(string::from_bytes(bs[i..]), closer) {
        Some(i + string::len(closer))
    } else {
        scan_raw_closer(bs, i + 1, closer)
    }
}

fn scan_raw_string(bs: Slice<Byte>, start: Int) -> (token::Token, Option<diag::Diagnostic>) {
    let hash_end = scan_while(bs, start + 1, |c| c == '#');
    let hashes = hash_end - (start + 1);
    if byte_at(bs, hash_end) != '"' {
        let lit = slice_str(bs, start, hash_end);
        (token::Token { kind: token::Kind::Illegal, lit, pos: start, end: hash_end },
         Some(diag::err_at(start, hash_end, "malformed raw string literal")))
    } else {
        let closer = string::concat("\"", strings::repeat("#", hashes));
        match scan_raw_closer(bs, hash_end + 1, closer) {
            .Some(end) -> (token::Token { kind: token::Kind::StringLit, lit: slice_str(bs, start, end), pos: start, end }, None),
            .None -> {
                let end = slice::len(bs);
                (token::Token { kind: token::Kind::StringLit, lit: slice_str(bs, start, end), pos: start, end },
                 Some(diag::err_at(start, end, "unterminated raw string literal")))
            }
        }
    }
}

fn scan_ident(bs: Slice<Byte>, start: Int) -> (token::Token, Option<diag::Diagnostic>) {
    let c1 = byte_at(bs, start + 1);
    if bs[start] == 'r' && (c1 == '"' || c1 == '#') {
        scan_raw_string(bs, start)
    } else {
        let end = scan_while(bs, start, is_ident_part);
        let lit = slice_str(bs, start, end);
        let kind = token::lookup(lit);
        let kept_lit = if kind == token::Kind::Ident || kind == token::Kind::Uident { lit } else { "" };
        (token::Token { kind, lit: kept_lit, pos: start, end }, None)
    }
}

fn single_op(c: Byte) -> Option<token::Kind> {
    if c == '(' { Some(token::Kind::LParen) }
    else if c == ')' { Some(token::Kind::RParen) }
    else if c == '{' { Some(token::Kind::LBrace) }
    else if c == '}' { Some(token::Kind::RBrace) }
    else if c == '[' { Some(token::Kind::LBrack) }
    else if c == ']' { Some(token::Kind::RBrack) }
    else if c == ',' { Some(token::Kind::Comma) }
    else if c == '.' { Some(token::Kind::Dot) }
    else if c == ':' { Some(token::Kind::Colon) }
    else if c == ';' { Some(token::Kind::Semi) }
    else if c == '@' { Some(token::Kind::At) }
    else if c == '+' { Some(token::Kind::Plus) }
    else if c == '-' { Some(token::Kind::Minus) }
    else if c == '*' { Some(token::Kind::Star) }
    else if c == '/' { Some(token::Kind::Slash) }
    else if c == '%' { Some(token::Kind::Percent) }
    else if c == '!' { Some(token::Kind::Bang) }
    else if c == '&' { Some(token::Kind::Amp) }
    else if c == '^' { Some(token::Kind::Caret) }
    else if c == '|' { Some(token::Kind::Pipe) }
    else if c == '<' { Some(token::Kind::Lt) }
    else if c == '>' { Some(token::Kind::Gt) }
    else if c == '=' { Some(token::Kind::Assign) }
    else if c == '$' { Some(token::Kind::Dollar) }
    else { None }
}

fn scan_operator(bs: Slice<Byte>, start: Int) -> (token::Token, Option<diag::Diagnostic>) {
    let s3 = slice_str(bs, start, start + 3);
    if s3 == "..=" { (token::Token { kind: token::Kind::DotDotEq, lit: "", pos: start, end: start + 3 }, None) }
    else if s3 == "<<=" { (token::Token { kind: token::Kind::ShlEq, lit: "", pos: start, end: start + 3 }, None) }
    else if s3 == ">>=" { (token::Token { kind: token::Kind::ShrEq, lit: "", pos: start, end: start + 3 }, None) }
    else {
        let s2 = slice_str(bs, start, start + 2);
        let op2 = if s2 == "->" { Some(token::Kind::Arrow) }
            else if s2 == "<-" { Some(token::Kind::LArrow) }
            else if s2 == "|>" { Some(token::Kind::PipeGt) }
            else if s2 == ".." { Some(token::Kind::DotDot) }
            else if s2 == "::" { Some(token::Kind::ColonColon) }
            else if s2 == "==" { Some(token::Kind::Eq) }
            else if s2 == "!=" { Some(token::Kind::Neq) }
            else if s2 == "<=" { Some(token::Kind::Le) }
            else if s2 == ">=" { Some(token::Kind::Ge) }
            else if s2 == "&&" { Some(token::Kind::AndAnd) }
            else if s2 == "||" { Some(token::Kind::OrOr) }
            else if s2 == "<<" { Some(token::Kind::Shl) }
            else if s2 == ">>" { Some(token::Kind::Shr) }
            else if s2 == "+=" { Some(token::Kind::PlusEq) }
            else if s2 == "-=" { Some(token::Kind::MinusEq) }
            else if s2 == "*=" { Some(token::Kind::StarEq) }
            else if s2 == "/=" { Some(token::Kind::SlashEq) }
            else if s2 == "%=" { Some(token::Kind::PercentEq) }
            else if s2 == "&=" { Some(token::Kind::AmpEq) }
            else if s2 == "|=" { Some(token::Kind::PipeEq) }
            else if s2 == "^=" { Some(token::Kind::CaretEq) }
            else { None };
        match op2 {
            .Some(k) -> (token::Token { kind: k, lit: "", pos: start, end: start + 2 }, None),
            .None -> match single_op(bs[start]) {
                .Some(k) -> (token::Token { kind: k, lit: "", pos: start, end: start + 1 }, None),
                .None -> {
                    let (r, w) = utf8::decodeRune(bs[start..]);
                    if r == utf8::runeError && w == 1 {
                        let end = start + 1;
                        let msg = fmt::sprintf("invalid UTF-8 byte 0x%02x", string::byte_to_int(bs[start]));
                        (token::Token { kind: token::Kind::Illegal, lit: slice_str(bs, start, end), pos: start, end },
                         Some(diag::err_at(start, end, msg)))
                    } else {
                        let end = start + w;
                        let ch = slice_str(bs, start, end);
                        let msg = string::concat("unexpected character ", strconv::quote(ch));
                        (token::Token { kind: token::Kind::Illegal, lit: ch, pos: start, end },
                         Some(diag::err_at(start, end, msg)))
                    }
                }
            }
        }
    }
}

fn scan_next(bs: Slice<Byte>, start: Int) -> (token::Token, Option<diag::Diagnostic>) {
    let c = bs[start];
    if is_ident_start(c) {
        scan_ident(bs, start)
    } else if is_digit(c) {
        scan_number(bs, start)
    } else if c == '"' {
        let (end, closed) = scan_quoted_end(bs, start + 1, '"');
        let lit = slice_str(bs, start, end);
        let d = if closed { None } else { Some(diag::err_at(start, end, "unterminated string literal")) };
        (token::Token { kind: token::Kind::StringLit, lit, pos: start, end }, d)
    } else if c == '\'' {
        let (end, closed) = scan_quoted_end(bs, start + 1, '\'');
        let lit = slice_str(bs, start, end);
        let d = if !closed {
            Some(diag::err_at(start, end, "unterminated byte literal"))
        } else {
            let rcount = utf8::runeCountInString(strlit::decode(lit));
            if rcount == 1 {
                None
            } else if rcount == 0 {
                Some(diag::err_at(start, end, "empty byte literal"))
            } else {
                Some(diag::err_at(start, end, "a byte literal must contain a single character"))
            }
        };
        (token::Token { kind: token::Kind::ByteLit, lit, pos: start, end }, d)
    } else {
        scan_operator(bs, start)
    }
}

fn lex_loop(
    bs: Slice<Byte>,
    i: Int,
    tokens: Slice<token::Token>,
    comments: Slice<token::Comment>,
    diags: Slice<diag::Diagnostic>
) -> LexOutput {
    let (pos, comms1, diags1) = skip_trivia(bs, i, comments, diags);
    if pos >= slice::len(bs) {
        let eof = token::Token { kind: token::Kind::Eof, lit: "", pos, end: pos };
        LexOutput { tokens: slice::append(tokens, eof), comments: comms1, diags: diags1 }
    } else {
        let (tok, opt_err) = scan_next(bs, pos);
        let diags2 = match opt_err {
            .Some(d) -> slice::append(diags1, d),
            .None -> diags1
        };
        lex_loop(bs, tok.end, slice::append(tokens, tok), comms1, diags2)
    }
}

pub fn tokenize(src: String) -> LexOutput {
    lex_loop(string::as_bytes(src), 0, slice::empty(), slice::empty(), slice::empty())
}
