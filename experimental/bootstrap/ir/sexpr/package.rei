import "strconv"

pub type Sexpr =
    | Atom(String)
    | List(Slice<Sexpr>) derive(Eq)

pub type ParseError = { offset: Int, message: String } derive(Eq)

pub fn atom(text: String) -> Sexpr {
    .Atom(text)
}

pub fn str(text: String) -> Sexpr {
    .Atom(strconv::quote(text))
}

pub fn int(n: Int) -> Sexpr {
    .Atom(strconv::itoa(n))
}

pub fn bool_flag(b: Bool) -> Sexpr {
    if b { .Atom("#t") } else { .Atom("#f") }
}

pub fn list(items: Slice<Sexpr>) -> Sexpr {
    .List(items)
}

pub fn render(s: Sexpr) -> String {
    match s {
        .Atom(text) -> text,
        .List(items) -> {
            let parts = slice::map(items, |it| render(it));
            string::concat("(", string::concat(string::join(parts, " "), ")"))
        }
    }
}

pub fn render_lines(forms: Slice<Sexpr>) -> String {
    if slice::len(forms) == 0 {
        ""
    } else {
        let lines = slice::map(forms, |f| render(f));
        string::concat(string::join(lines, "\n"), "\n")
    }
}

fn is_space(b: Byte) -> Bool {
    b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

fn is_delim(b: Byte) -> Bool {
    is_space(b) || b == '(' || b == ')'
}

fn skip_line(bs: Slice<Byte>, i: Int) -> Int {
    if i >= slice::len(bs) || bs[i] == '\n' {
        i
    } else {
        skip_line(bs, i + 1)
    }
}

fn skip_trivia(bs: Slice<Byte>, i: Int) -> Int {
    if i >= slice::len(bs) {
        i
    } else if is_space(bs[i]) {
        skip_trivia(bs, i + 1)
    } else if bs[i] == ';' {
        skip_trivia(bs, skip_line(bs, i + 1))
    } else {
        i
    }
}

fn scan_string_end(bs: Slice<Byte>, j: Int) -> Result<Int, ParseError> {
    if j >= slice::len(bs) {
        Err(ParseError { offset: j, message: "unterminated string atom" })
    } else if bs[j] == '\\' {
        scan_string_end(bs, j + 2)
    } else if bs[j] == '"' {
        Ok(j + 1)
    } else {
        scan_string_end(bs, j + 1)
    }
}

fn scan_atom_end(bs: Slice<Byte>, j: Int) -> Int {
    if j >= slice::len(bs) || is_delim(bs[j]) {
        j
    } else {
        scan_atom_end(bs, j + 1)
    }
}

fn parse_list_items(bs: Slice<Byte>, i: Int, acc: Slice<Sexpr>) -> Result<(Slice<Sexpr>, Int), ParseError> {
    let k = skip_trivia(bs, i);
    if k >= slice::len(bs) {
        Err(ParseError { offset: k, message: "unterminated list" })
    } else if bs[k] == ')' {
        Ok((acc, k + 1))
    } else {
        use (item, next) <- result::try(parse_one(bs, k));
        parse_list_items(bs, next, slice::append(acc, item))
    }
}

fn parse_one(bs: Slice<Byte>, start: Int) -> Result<(Sexpr, Int), ParseError> {
    let i = skip_trivia(bs, start);
    if i >= slice::len(bs) {
        Err(ParseError { offset: i, message: "unexpected end of input" })
    } else if bs[i] == '(' {
        use (items, next) <- result::try(parse_list_items(bs, i + 1, slice::empty()));
        Ok((Sexpr::List(items), next))
    } else if bs[i] == ')' {
        Err(ParseError { offset: i, message: "unexpected ')'" })
    } else if bs[i] == '"' {
        use end <- result::try(scan_string_end(bs, i + 1));
        Ok((Sexpr::Atom(string::from_bytes(bs[i..end])), end))
    } else {
        let end = scan_atom_end(bs, i);
        Ok((Sexpr::Atom(string::from_bytes(bs[i..end])), end))
    }
}

fn parse_all_from(bs: Slice<Byte>, i: Int, acc: Slice<Sexpr>) -> Result<Slice<Sexpr>, ParseError> {
    let k = skip_trivia(bs, i);
    if k >= slice::len(bs) {
        Ok(acc)
    } else {
        use (form, next) <- result::try(parse_one(bs, k));
        parse_all_from(bs, next, slice::append(acc, form))
    }
}

pub fn parse_forms(text: String) -> Result<Slice<Sexpr>, ParseError> {
    parse_all_from(string::as_bytes(text), 0, slice::empty())
}

pub fn as_list(s: Sexpr) -> Result<Slice<Sexpr>, String> {
    match s {
        .List(items) -> Ok(items),
        .Atom(t) -> Err(string::concat("expected list, got atom ", t))
    }
}

pub fn as_atom(s: Sexpr) -> Result<String, String> {
    match s {
        .Atom(t) -> Ok(t),
        .List(_) -> Err("expected atom, got list")
    }
}

pub fn as_quoted(s: Sexpr) -> Result<String, String> {
    use raw <- result::try(as_atom(s));
    let (unq, err) = strconv::unquote(raw);
    match err {
        .Some(_) -> Err(string::concat("invalid quoted string: ", raw)),
        .None -> Ok(unq)
    }
}

pub fn as_bool(s: Sexpr) -> Result<Bool, String> {
    use raw <- result::try(as_atom(s));
    if raw == "#t" {
        Ok(true)
    } else if raw == "#f" {
        Ok(false)
    } else {
        Err(string::concat("expected #t or #f, got ", raw))
    }
}

pub fn as_int(s: Sexpr) -> Result<Int, String> {
    use raw <- result::try(as_atom(s));
    let (n, err) = strconv::atoi(raw);
    match err {
        .Some(_) -> Err(string::concat("invalid integer: ", raw)),
        .None -> Ok(n)
    }
}

pub fn at(items: Slice<Sexpr>, index: Int) -> Result<Sexpr, String> {
    if index < 0 || index >= slice::len(items) {
        Err("missing element in S-expression list")
    } else {
        Ok(items[index])
    }
}

pub fn head(items: Slice<Sexpr>) -> Result<String, String> {
    use first <- result::try(at(items, 0));
    as_atom(first)
}

pub fn atom_at(items: Slice<Sexpr>, index: Int) -> Result<String, String> {
    use item <- result::try(at(items, index));
    as_atom(item)
}

pub fn str_at(items: Slice<Sexpr>, index: Int) -> Result<String, String> {
    use item <- result::try(at(items, index));
    as_quoted(item)
}

pub fn bool_at(items: Slice<Sexpr>, index: Int) -> Result<Bool, String> {
    use item <- result::try(at(items, index));
    as_bool(item)
}

pub fn int_at(items: Slice<Sexpr>, index: Int) -> Result<Int, String> {
    use item <- result::try(at(items, index));
    as_int(item)
}

pub fn list_at(items: Slice<Sexpr>, index: Int) -> Result<Slice<Sexpr>, String> {
    use item <- result::try(at(items, index));
    as_list(item)
}

pub fn map_result(xs: Slice<a>, f: fn(a) -> Result<b, e>) -> Result<Slice<b>, e> {
    slice::fold(xs, Ok(slice::empty()), |acc, x| {
        use items <- result::try(acc);
        use y <- result::try(f(x));
        Ok(slice::append(items, y))
    })
}
