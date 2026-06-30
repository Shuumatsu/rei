// Package types is the rei-authored semantic type representation: the bootstrap
// mirror of typesys (STATICS.md §2). It is the single source of truth for the
// types shared by the checker, the core calculus (package core), and code
// generation — the core tree annotates every node with a Type from here, so there
// is no second, syntactic type representation (docs/design/IR.md §2). Like the Go
// original there is no generalization: schemes come only from top-level `fn`
// annotations, and locals are monomorphic.

// Type is a rei type (STATICS.md §2). `&`/`&mut` survive here because the
// read/write distinction is checked statically; code generation erases both to a
// Go pointer (DYNAMICS.md §2).
pub type Type =
    | Con { name: String, args: Slice<Type> }   // base (Int…), builtin (Slice<a>, Map<k,v>), or a declared record/ADT D<τ̄>
    | Var(String)                               // a rigid type variable from a signature and its `where` clause
    | Meta(Int)                                 // an unsolved unification variable, identified by id
    | Fn { params: Slice<Type>, result: Type }   // fn(τ̄) -> τ_r
    | Ref { mutable: Bool, elem: Type }         // &τ / &mut τ
    | Tuple(Slice<Type>)                         // an n-ary tuple, n ≥ 2

// Constraint is a capability/interface bound on a type variable: a Con-shaped name
// with arguments — a built-in capability (Comparable, Ord, Eq, Hash, Show, Clone;
// no args) or a possibly-generic interface (e.g. Iterator<a>).
pub type Constraint = { name: String, args: Slice<Type> }

// VarBounds pairs one quantified variable with its declared constraints.
pub type VarBounds = { var: String, constraints: Slice<Constraint> }

// Scheme is a top-level signature ∀ā. Q ⇒ τ (STATICS.md §2): the quantified
// variables, their bounds, and the body type.
pub type Scheme = { vars: Slice<String>, bounds: Slice<VarBounds>, ty: Type }
