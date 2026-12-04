import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/syntax/token"
import "rei.bootstrap/surface"
import "strconv"
import "strings"

pub type Cursor = {
    src: String,
    toks: Slice<token::Token>,
    pos: Int,
    split_pos: Int,
    split_tok: token::Token,
    comments: Slice<token::Comment>,
    comment_cursor: Int,
    no_struct: Bool,
    saved_no_struct: Slice<Bool>,
    panicking: Bool,
    diags: Slice<diag::Diagnostic>
}

pub fn new_cursor(src: String, toks: Slice<token::Token>, comments: Slice<token::Comment>, diags: Slice<diag::Diagnostic>) -> Cursor {
    let dummy = token::Token { kind: token::Kind::Eof, lit: "", pos: 0, end: 0 };
    Cursor {
        src,
        toks,
        pos: 0,
        split_pos: -1,
        split_tok: dummy,
        comments,
        comment_cursor: 0,
        no_struct: false,
        saved_no_struct: slice::empty(),
        panicking: false,
        diags
    }
}

pub fn tok_at(c: &Cursor, i: Int) -> token::Token {
    if i == c.split_pos {
        c.split_tok
    } else if i >= slice::len(c.toks) {
        c.toks[slice::len(c.toks) - 1]
    } else {
        c.toks[i]
    }
}

pub fn at(c: &Cursor) -> token::Token {
    tok_at(c, c.pos)
}

pub fn raw(c: &Cursor, offset: Int) -> token::Token {
    let i = c.pos + offset;
    if i >= slice::len(c.toks) {
        c.toks[slice::len(c.toks) - 1]
    } else {
        c.toks[i]
    }
}

pub fn is_kind(c: &Cursor, k: token::Kind) -> Bool {
    at(c).kind == k
}

pub fn prev_end(c: &Cursor) -> Int {
    if c.pos == 0 {
        tok_at(c, 0).pos
    } else {
        tok_at(c, c.pos - 1).end
    }
}

pub fn advance(c: &mut Cursor) -> token::Token {
    let t = at(c);
    if t.kind != token::Kind::Eof {
        if c.pos == c.split_pos {
            c.split_pos = -1;
        };
        c.pos = c.pos + 1;
    };
    t
}

pub fn accept(c: &mut Cursor, k: token::Kind) -> Option<token::Token> {
    if is_kind(c, k) {
        Some(advance(c))
    } else {
        None
    }
}

pub fn desc(t: token::Token) -> String {
    if t.lit != "" {
        string::join([token::kind_str(t.kind), " ", strconv::quote(t.lit)], "")
    } else {
        token::kind_str(t.kind)
    }
}

pub fn error_at(c: &mut Cursor, pos: Int, msg: String) -> Unit {
    c.diags = slice::append(c.diags, diag::err(pos, msg));
}

pub fn expected(c: &mut Cursor, what: String) -> Unit {
    if !c.panicking {
        let t = at(c);
        if t.kind != token::Kind::Illegal {
            error_at(c, t.pos, string::join(["expected ", what, ", found ", desc(t)], ""));
        };
        c.panicking = true;
    };
}

pub fn expect(c: &mut Cursor, k: token::Kind) -> token::Token {
    if is_kind(c, k) {
        advance(c)
    } else {
        let t = at(c);
        if !c.panicking {
            if t.kind != token::Kind::Illegal {
                error_at(c, t.pos, string::join(["expected ", token::kind_str(k), ", found ", desc(t)], ""));
            };
            c.panicking = true;
        };
        t
    }
}

pub fn push_suppress(c: &mut Cursor) -> Unit {
    c.saved_no_struct = slice::append(c.saved_no_struct, c.no_struct);
    c.no_struct = false;
}

pub fn pop_suppress(c: &mut Cursor) -> Unit {
    let n = slice::len(c.saved_no_struct) - 1;
    c.no_struct = c.saved_no_struct[n];
    c.saved_no_struct = c.saved_no_struct[..n];
}

pub fn close_angle(c: &mut Cursor) -> Unit {
    let t = at(c);
    match t.kind {
        .Gt -> { let _ = advance(c); },
        .Shr -> {
            c.split_tok = token::Token { kind: token::Kind::Gt, lit: "", pos: t.pos + 1, end: t.end };
            c.split_pos = c.pos;
        },
        .Ge -> {
            c.split_tok = token::Token { kind: token::Kind::Assign, lit: "", pos: t.pos + 1, end: t.end };
            c.split_pos = c.pos;
        },
        .ShrEq -> {
            c.split_tok = token::Token { kind: token::Kind::Ge, lit: "", pos: t.pos + 1, end: t.end };
            c.split_pos = c.pos;
        },
        _ -> expected(c, "'>' to close type arguments")
    }
}

fn sync_loop(c: &mut Cursor, close: token::Kind, depth: Int) -> Unit {
    if !is_kind(c, token::Kind::Eof) {
        let k = at(c).kind;
        if depth == 0 && (k == close || k == token::Kind::Semi || k == token::Kind::Comma) {
            ()
        } else {
            let next_depth = match k {
                .LParen | .LBrack | .LBrace -> depth + 1,
                .RParen | .RBrack | .RBrace -> if depth > 0 { depth - 1 } else { 0 },
                _ -> depth
            };
            let _ = advance(c);
            sync_loop(c, close, next_depth)
        }
    }
}

pub fn sync(c: &mut Cursor, close: token::Kind) -> Unit {
    sync_loop(c, close, 0);
    c.panicking = false;
}

pub fn skip_semis_and_commas(c: &mut Cursor) -> Unit {
    if is_kind(c, token::Kind::Semi) || is_kind(c, token::Kind::Comma) {
        let _ = advance(c);
        skip_semis_and_commas(c)
    }
}

pub fn skip_semis(c: &mut Cursor) -> Unit {
    if is_kind(c, token::Kind::Semi) {
        let _ = advance(c);
        skip_semis(c)
    }
}

pub fn end_stmt(c: &mut Cursor) -> Unit {
    if is_kind(c, token::Kind::Semi) {
        c.panicking = false;
    };
    skip_semis(c)
}

pub fn sync_decl(c: &mut Cursor) -> Unit {
    c.panicking = false;
    sync_decl_loop(c)
}

fn sync_decl_loop(c: &mut Cursor) -> Unit {
    if !is_kind(c, token::Kind::Eof) {
        match at(c).kind {
            .Pub | .Fn | .TypeKw | .Interface | .Impl | .Using | .Import -> (),
            _ -> {
                let _ = advance(c);
                sync_decl_loop(c)
            }
        }
    }
}

pub fn sync_stmt(c: &mut Cursor) -> Unit {
    c.panicking = false;
    sync_stmt_loop(c)
}

fn sync_stmt_loop(c: &mut Cursor) -> Unit {
    if !is_kind(c, token::Kind::Eof) && !is_kind(c, token::Kind::RBrace) && !is_kind(c, token::Kind::Semi) {
        let _ = advance(c);
        sync_stmt_loop(c)
    }
}

fn on_preceding_line(src: String, end: Int, start: Int) -> Bool {
    if end < 0 || end > start || start > string::len(src) {
        false
    } else {
        let sub = string::from_bytes(string::as_bytes(src)[end..start]);
        strings::count(sub, "\n") == 1
    }
}

fn doc_line(text: String) -> String {
    let s1 = strings::trimPrefix(text, "///");
    let s2 = strings::trimPrefix(s1, " ");
    strings::trimRight(s2, " \t\r")
}

fn advance_comment_cursor(c: &mut Cursor, decl_start: Int) -> Unit {
    if c.comment_cursor < slice::len(c.comments) && c.comments[c.comment_cursor].pos < decl_start {
        c.comment_cursor = c.comment_cursor + 1;
        advance_comment_cursor(c, decl_start)
    }
}

fn find_doc_begin(c: &Cursor, begin: Int) -> Int {
    if begin > 0 && token::is_doc_comment(c.comments[begin - 1])
        && on_preceding_line(c.src, c.comments[begin - 1].end, c.comments[begin].pos) {
        find_doc_begin(c, begin - 1)
    } else {
        begin
    }
}

pub fn doc_for(c: &mut Cursor, decl_start: Int) -> String {
    advance_comment_cursor(c, decl_start);
    let end = c.comment_cursor;
    if end == 0 || !token::is_doc_comment(c.comments[end - 1]) || !on_preceding_line(c.src, c.comments[end - 1].end, decl_start) {
        ""
    } else {
        let begin = find_doc_begin(c, end - 1);
        let lines = slice::map(c.comments[begin..end], |cm| doc_line(cm.text));
        string::join(lines, "\n")
    }
}

pub fn bin_op(k: token::Kind) -> Option<surface::BinOp> {
    match k {
        .Plus -> Some(surface::BinOp::Add),
        .Minus -> Some(surface::BinOp::Sub),
        .Star -> Some(surface::BinOp::Mul),
        .Slash -> Some(surface::BinOp::Quo),
        .Percent -> Some(surface::BinOp::Rem),
        .Eq -> Some(surface::BinOp::Eq),
        .Neq -> Some(surface::BinOp::Ne),
        .Lt -> Some(surface::BinOp::Lt),
        .Le -> Some(surface::BinOp::Le),
        .Gt -> Some(surface::BinOp::Gt),
        .Ge -> Some(surface::BinOp::Ge),
        .AndAnd -> Some(surface::BinOp::And),
        .OrOr -> Some(surface::BinOp::Or),
        .Amp -> Some(surface::BinOp::BitAnd),
        .Pipe -> Some(surface::BinOp::BitOr),
        .Caret -> Some(surface::BinOp::BitXor),
        .Shl -> Some(surface::BinOp::Shl),
        .Shr -> Some(surface::BinOp::Shr),
        .PipeGt -> Some(surface::BinOp::PipeOp),
        .Dollar -> Some(surface::BinOp::Dollar),
        _ -> None
    }
}

pub fn un_op(k: token::Kind) -> Option<surface::UnOp> {
    match k {
        .Minus -> Some(surface::UnOp::Neg),
        .Bang -> Some(surface::UnOp::Not),
        .Star -> Some(surface::UnOp::Deref),
        .Amp -> Some(surface::UnOp::Ref),
        _ -> None
    }
}

pub fn assign_op(k: token::Kind) -> Option<surface::AssignOp> {
    match k {
        .Assign -> Some(surface::AssignOp::Assign),
        .PlusEq -> Some(surface::AssignOp::AddAssign),
        .MinusEq -> Some(surface::AssignOp::SubAssign),
        .StarEq -> Some(surface::AssignOp::MulAssign),
        .SlashEq -> Some(surface::AssignOp::QuoAssign),
        .PercentEq -> Some(surface::AssignOp::RemAssign),
        .AmpEq -> Some(surface::AssignOp::AndAssign),
        .PipeEq -> Some(surface::AssignOp::OrAssign),
        .CaretEq -> Some(surface::AssignOp::XorAssign),
        .ShlEq -> Some(surface::AssignOp::ShlAssign),
        .ShrEq -> Some(surface::AssignOp::ShrAssign),
        _ -> None
    }
}

pub fn lit_kind(k: token::Kind) -> Option<surface::LitKind> {
    match k {
        .IntLit -> Some(surface::LitKind::LitInt),
        .FloatLit -> Some(surface::LitKind::LitFloat),
        .StringLit -> Some(surface::LitKind::LitString),
        .ByteLit -> Some(surface::LitKind::LitByte),
        .True | .False -> Some(surface::LitKind::LitBool),
        _ -> None
    }
}
