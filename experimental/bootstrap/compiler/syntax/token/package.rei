import "strconv"
import "strings"

pub type Kind =
    | Illegal | Eof | Newline
    | Ident | Uident | IntLit | FloatLit | StringLit | ByteLit
    | Pub | Fn | TypeKw | Interface | Impl | Derive | Where | Let | Mut
    | Use | Using | Match | If | Else | Import | As | SelfKw | True | False | Unsafe
    | Union | While | For | In | Break | Continue | Return | Loop | Trait | Mod | Test
    | LParen | RParen | LBrace | RBrace | LBrack | RBrack
    | Comma | Dot | Colon | Semi | At
    | Plus | Minus | Star | Slash | Percent | Bang | Amp | Caret | Pipe | Lt | Gt | Assign | Dollar
    | Arrow | LArrow | PipeGt | DotDot | DotDotEq
    | Eq | Neq | Le | Ge | AndAnd | OrOr | Shl | Shr
    | PlusEq | MinusEq | StarEq | SlashEq | PercentEq | AmpEq | PipeEq | CaretEq | ShlEq | ShrEq
    | ColonColon derive(Eq)

pub type Token = {
    kind: Kind,
    lit: String,
    pos: Int,
    end: Int
} derive(Eq)

pub type Comment = {
    text: String,
    pos: Int,
    end: Int
} derive(Eq)

pub fn is_doc_comment(c: Comment) -> Bool {
    strings::hasPrefix(c.text, "///") && !strings::hasPrefix(c.text, "////")
}

pub fn is_keyword(k: Kind) -> Bool {
    match k {
        .Pub | .Fn | .TypeKw | .Interface | .Impl | .Derive | .Where | .Let | .Mut
        | .Use | .Using | .Match | .If | .Else | .Import | .As | .SelfKw | .True | .False | .Unsafe -> true,
        _ -> false
    }
}

pub fn is_reserved(k: Kind) -> Bool {
    match k {
        .Union | .While | .For | .In | .Break | .Continue | .Return | .Loop | .Trait | .Mod | .Test -> true,
        _ -> false
    }
}

pub fn lookup(ident: String) -> Kind {
    if ident == "" { .Illegal }
    else if ident == "pub" { .Pub }
    else if ident == "fn" { .Fn }
    else if ident == "type" { .TypeKw }
    else if ident == "interface" { .Interface }
    else if ident == "impl" { .Impl }
    else if ident == "derive" { .Derive }
    else if ident == "where" { .Where }
    else if ident == "let" { .Let }
    else if ident == "mut" { .Mut }
    else if ident == "use" { .Use }
    else if ident == "using" { .Using }
    else if ident == "match" { .Match }
    else if ident == "if" { .If }
    else if ident == "else" { .Else }
    else if ident == "import" { .Import }
    else if ident == "as" { .As }
    else if ident == "self" { .SelfKw }
    else if ident == "true" { .True }
    else if ident == "false" { .False }
    else if ident == "unsafe" { .Unsafe }
    else if ident == "union" { .Union }
    else if ident == "while" { .While }
    else if ident == "for" { .For }
    else if ident == "in" { .In }
    else if ident == "break" { .Break }
    else if ident == "continue" { .Continue }
    else if ident == "return" { .Return }
    else if ident == "loop" { .Loop }
    else if ident == "trait" { .Trait }
    else if ident == "mod" { .Mod }
    else if ident == "test" { .Test }
    else {
        let bs = string::as_bytes(ident);
        let c = bs[0];
        if c >= 'A' && c <= 'Z' { .Uident } else { .Ident }
    }
}

pub fn kind_str(k: Kind) -> String {
    match k {
        .Illegal -> "ILLEGAL", .Eof -> "EOF", .Newline -> "NEWLINE",
        .Ident -> "IDENT", .Uident -> "UIDENT", .IntLit -> "INT", .FloatLit -> "FLOAT",
        .StringLit -> "STRING", .ByteLit -> "BYTE",
        .Pub -> "pub", .Fn -> "fn", .TypeKw -> "type", .Interface -> "interface", .Impl -> "impl",
        .Derive -> "derive", .Where -> "where", .Let -> "let", .Mut -> "mut", .Use -> "use", .Using -> "using",
        .Match -> "match", .If -> "if", .Else -> "else", .Import -> "import", .As -> "as",
        .SelfKw -> "self", .True -> "true", .False -> "false", .Unsafe -> "unsafe",
        .Union -> "union", .While -> "while", .For -> "for", .In -> "in", .Break -> "break",
        .Continue -> "continue", .Return -> "return", .Loop -> "loop", .Trait -> "trait", .Mod -> "mod", .Test -> "test",
        .LParen -> "(", .RParen -> ")", .LBrace -> "{", .RBrace -> "}", .LBrack -> "[", .RBrack -> "]",
        .Comma -> ",", .Dot -> ".", .Colon -> ":", .Semi -> ";", .At -> "@",
        .Plus -> "+", .Minus -> "-", .Star -> "*", .Slash -> "/", .Percent -> "%", .Bang -> "!",
        .Amp -> "&", .Caret -> "^", .Pipe -> "|", .Lt -> "<", .Gt -> ">", .Assign -> "=", .Dollar -> "$",
        .Arrow -> "->", .LArrow -> "<-", .PipeGt -> "|>", .DotDot -> "..", .DotDotEq -> "..=",
        .Eq -> "==", .Neq -> "!=", .Le -> "<=", .Ge -> ">=", .AndAnd -> "&&", .OrOr -> "||",
        .Shl -> "<<", .Shr -> ">>", .PlusEq -> "+=", .MinusEq -> "-=", .StarEq -> "*=",
        .SlashEq -> "/=", .PercentEq -> "%=", .AmpEq -> "&=", .PipeEq -> "|=", .CaretEq -> "^=",
        .ShlEq -> "<<=", .ShrEq -> ">>=", .ColonColon -> "::"
    }
}

pub fn token_str(t: Token) -> String {
    if t.lit != "" && t.kind != Kind::Newline {
        string::join([kind_str(t.kind), "(", strconv::quote(t.lit), ")"], "")
    } else {
        kind_str(t.kind)
    }
}
