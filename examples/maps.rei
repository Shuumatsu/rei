// Maps (DYNAMICS.md §2 — `Map<k, v>` is a Go `map[k]v`).
//
// A `Map<k, v>` is a hash map from keys to values; the key type must be
// `Comparable` (the prelude bound on `Map`). The `map` module builds and queries
// maps: `empty`, `set`, `get`, `len`, `contains`. `map.empty()` has no argument to
// infer its types from, so annotate the binding (`let m: Map<K, V> = map.empty()`)
// — the compiler supplies the type arguments. `map.set` returns the map (a Go map
// is a reference, like a List is a slice), so build by threading it.
//
// Run it:  rei run examples/maps.rei

// Build a small word-count-like map and total its values.
fn totals() -> Int {
    let m: Map<String, Int> = map::empty();
    let m1 = map::set(m, "apples", 3);
    let m2 = map::set(m1, "pears", 5);
    let m3 = map::set(m2, "apples", 4); // overwrites the earlier "apples"
    // get returns Option<v>: Some when present, None otherwise.
    let apples = option::or(map::get(m3, "apples"), 0);
    let pears = option::or(map::get(m3, "pears"), 0);
    let missing = option::or(map::get(m3, "bananas"), 0);
    apples + pears + missing // 4 + 5 + 0 = 9
}

fn main() -> Unit {
    let m: Map<String, Int> = map::empty();
    let m1 = map::set(m, "x", 10);
    let m2 = map::set(m1, "y", 20);

    debug::printf("len={}\n", map::len(m2)); // 2
    debug::printf("has x={} has z={}\n", map::contains(m2, "x"), map::contains(m2, "z"));

    match map::get(m2, "y") {
        .Some(v) -> debug::printf("y={}\n", v), // 20
        .None -> debug::printf("y absent\n")
    };

    debug::printf("totals={}\n", totals()) // 9
}
