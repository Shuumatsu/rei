// The functional cons List (rei.dev/std/list).
//
// `List` is NOT a builtin — it is an ordinary rei library shipped with the
// toolchain, imported explicitly (no go.mod entry needed, like Go's stdlib). It is
// a singly-linked `Nil | Cons(a, List<a>)`: O(1) prepend (`cons`) and head/tail,
// versus the builtin `Slice<T>` (a Go `[]T`) which gives O(1) index/length and Go
// interop. `list::from_slice`/`list::to_slice` bridge the two.
//
// Run it:  rei run examples/list.rei
import "rei.dev/std/list"

fn main() -> Unit {
    // Build a List from a Slice literal, then transform it functionally.
    let xs = list::from_slice([1, 2, 3, 4, 5]);
    let evens = list::filter(xs, |n| n % 2 == 0);
    let doubled = list::map(xs, |n| n * 2);
    let total = list::foldl(xs, 0, |acc, x| acc + x);

    // O(1) prepend (structural sharing) and head/tail.
    let bigger = list::cons(0, xs);

    debug::printf(
        "len={} evens={} sum={} has3={} doubled_head={} reversed_head={}\n",
        list::len(xs),
        list::len(evens),
        total,
        list::contains(xs, 3),
        list::to_slice(doubled)[0],
        list::to_slice(list::reverse(bigger))[0])
}
