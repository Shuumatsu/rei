// util.rei — small generic list helpers the prelude does not provide (it exposes
// only slice::map/filter/len). rei list literals allow a single trailing spread,
// so concatenation is an explicit fold.

pub fn cat(xs: Slice<a>, ys: Slice<a>) -> Slice<a> {
    match xs {
        [] -> ys,
        [head, ..tail] -> [head, ..cat(tail, ys)],
        _ -> ys
    }
}

pub fn flatten(xss: Slice<Slice<a>>) -> Slice<a> {
    match xss {
        [] -> ([] : Slice<a>),
        [head, ..tail] -> cat(head, flatten(tail)),
        _ -> ([] : Slice<a>)
    }
}

pub fn flat_map(xs: Slice<a>, f: fn(a) -> Slice<b>) -> Slice<b> {
    flatten(slice::map(xs, f))
}
