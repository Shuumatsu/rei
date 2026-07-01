// Deriving capabilities (GRAMMAR.md §9.1; STATICS.md §5).
//
// `derive(…)` on a `type` synthesizes standard capabilities so a user type gains
// built-in behavior. `derive(Eq)` provides structural equality (`==` / `!=`);
// `derive(Show)` provides a value rendering used by `debug.print` / `debug.printf`.
// Capabilities are also what `where` bounds require (see generics.rei): a type
// must `derive(Eq)` to be used where `Comparable` / `Eq` is demanded.
//
// Run it:  rei run examples/derive.rei

// `derive(Eq, Show)`: equality and a display rendering for this enumeration.
type Suit = Hearts | Diamonds | Clubs | Spades derive(Eq, Show)

// `derive(Ord)` adds ordering: `<` / `>` / `<=` / `>=` compare by variant
// declaration order (Low < Medium < High), then field-wise for payloads. Every
// field must itself be Ord (here there are none — a pure ordered enum).
type Priority = Low | Medium | High derive(Ord, Eq, Show)

// Records derive too; equality is field-wise, rendering is structural. Ordering is
// lexicographic over the fields, so `rank` dominates, then `suit`.
type Card = { rank: Int, suit: Suit } derive(Eq, Show)

// A generic function that needs `Comparable` (the bound `==` requires). A type is
// Comparable once it derives Eq, so `Suit` and `Card` both qualify (see
// generics.rei for bounds in depth).
fn count_equal(a: t, b: t) -> Int where t: Comparable {
    if a == b { 1 } else { 0 }
}

fn main() -> Unit {
    // `==` and `!=` come from derive(Eq), on both the enum and the record.
    debug::printf("Hearts==Hearts: {}\n", Suit::Hearts == Suit::Hearts);
    debug::printf("Hearts==Spades: {}\n", Suit::Hearts == Suit::Spades);

    let c1 = Card { rank: 10, suit: Suit::Clubs };
    let c2 = Card { rank: 10, suit: Suit::Clubs };
    let c3 = Card { rank: 9, suit: Suit::Clubs };
    debug::printf("c1==c2: {}  c1==c3: {}\n", c1 == c2, c1 == c3);

    // derive(Ord): `<` / `>` order by variant declaration order.
    debug::printf("Low < High: {}  High <= Medium: {}\n",
        Priority::Low < Priority::High, Priority::High <= Priority::Medium);

    // derive(Show) lets debug.print render the value's structure.
    debug::print(Suit::Diamonds);
    debug::print(c1);

    // The derived Eq satisfies the `Comparable` bound demanded by `count_equal`.
    debug::printf("count_equal(Spades, Spades)={}\n", count_equal(Suit::Spades, Suit::Spades))
}
