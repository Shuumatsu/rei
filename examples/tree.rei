// A recursive, generic algebraic data type (GRAMMAR.md §9.1; STATICS.md §9).
//
// `Tree<a>` is generic in its element type and *recursive* — a `Node` holds two
// sub-`Tree<a>`s. Operations are recursive functions whose `match` peels one layer;
// the compiler checks the match is exhaustive over `Leaf`/`Node`. See adts.rei for
// the ADT basics and generics.rei for type parameters and bounds.
//
// Run it:  rei run examples/tree.rei

type Tree<a> = Leaf | Node { left: Tree<a>, value: a, right: Tree<a> }

// `map_tree` is generic: it transforms every element with `f`, producing a
// `Tree<b>`. The element type `a` is pinned by `f`'s parameter, so a call infers
// the type arguments — a generic operation over the generic tree.
fn map_tree(t: Tree<a>, f: fn(a) -> b) -> Tree<b> {
    match t {
        .Leaf -> Tree::Leaf,
        .Node { left, value, right } ->
            Tree::Node { left: map_tree(left, f), value: f(value), right: map_tree(right, f) }
    }
}

// `sum` folds a `Tree<Int>` to an Int (its element type is concrete here).
fn sum(t: Tree<Int>) -> Int {
    match t {
        .Leaf -> 0,
        .Node { left, value, right } -> sum(left) + value + sum(right)
    }
}

// `depth` is generic in the element: it never inspects a value, so it works for
// any `Tree<a>`. The element type `a` occurs only inside the `Tree<a>` argument —
// which Go cannot infer through (an ADT is a Go interface) — so the compiler
// supplies it as an explicit type argument at each recursive call.
fn depth(t: Tree<a>) -> Int {
    match t {
        .Leaf -> 0,
        .Node { left, right } -> 1 + max(depth(left), depth(right))
    }
}

fn max(a: Int, b: Int) -> Int {
    if a > b { a } else { b }
}

fn node(left: Tree<Int>, value: Int, right: Tree<Int>) -> Tree<Int> {
    Tree::Node { left, value, right }
}

fn main() -> Unit {
    //        10
    //       /  \
    //      5    20
    //             \
    //             30
    let t = node(
        node(Tree::Leaf, 5, Tree::Leaf),
        10,
        node(Tree::Leaf, 20, node(Tree::Leaf, 30, Tree::Leaf)),
    );
    debug::printf("sum={} depth={}\n", sum(t), depth(t)); // sum=65 depth=3

    // Generic map: scale every value by 10, then re-fold.
    let scaled = map_tree(t, |n| n * 10);
    debug::printf("scaled sum={}\n", sum(scaled)) // 650
}
