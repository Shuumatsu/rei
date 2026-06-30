// util.rei — small generic list helpers the prelude does not provide.
//
// The prelude exposes only `slice::map`, `slice::filter`, and `slice::len`; the
// code generator also needs to append and flatten lists. rei's list literals
// allow a single *trailing* spread (`[x, ..rest]`), so concatenation is written
// as an explicit fold. These are generic over the element type `a`.

// concat appends ys after xs.
pub fn cat(xs: Slice<a>, ys: Slice<a>) -> Slice<a> {
    match xs {
        [] -> ys
        [head, ..tail] -> [head, ..cat(tail, ys)]
        // unreachable: [] and [head, ..tail] partition a list (FINDINGS §1).
        _ -> ys
    }
}

// flatten concatenates a list of lists, left to right.
pub fn flatten(xss: Slice<Slice<a>>) -> Slice<a> {
    match xss {
        [] -> ([] : Slice<a>)
        [head, ..tail] -> cat(head, flatten(tail))
        _ -> ([] : Slice<a>)
    }
}

// flat_map maps then flattens.
pub fn flat_map(xs: Slice<a>, f: fn(a) -> Slice<b>) -> Slice<b> {
    flatten(slice::map(xs, f))
}
