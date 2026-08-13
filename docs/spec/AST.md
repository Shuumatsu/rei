# rei — the surface tree

> **Status: normative.** This document is part of the rei language specification and defines the **surface tree**: the representation a rei implementation produces from source text and consumes to type-check, elaborate, and serve editor tooling. It specifies **rei v1**. Together with `GRAMMAR.md` (lexical and syntactic structure), `STATICS.md` (static semantics), `CORE.md` (the core representation), `INTERCHANGE.md` (the interchange form), `DYNAMICS.md` (dynamic semantics) and `MODULES.md` (the module system) it is the authoritative definition of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents are non-normative; where such a document disagrees with this specification, this specification governs.

rei has two staged representations, and both are contracts:

```
source ──parse──▶ surface tree ──elaborate──▶ core ──translate──▶ Go
                  AST.md (this)              CORE.md
```

They divide one job in two:

| | surface tree | core |
|---|---|---|
| **Job** | **fidelity** — what was written | **uniformity** — what it means |
| Sugar | kept, all of it | eliminated (`CORE.md` §1.5) |
| Positions | on every node (§2.1) | none |
| Types | *syntax*, unresolved (§1.2) | the solved semantic type language (`CORE.md` §2) |
| Well-formedness | fidelity and the grammar (§3) | a typing judgment (`CORE.md` §3) |
| Consumers | checking, elaboration, editor tooling | code generation |

The surface tree serves the two consumers that need source **as written**. Editor tooling answers about the program the programmer is looking at: go-to-definition on `pkg::item` requires knowing it was a path rather than a field, and hover and semantic tokens require seeing `|>`, `use` and a contextual `.C` rather than their expansions. Diagnostics have the same requirement — a message names `f $ x` — and since core carries no positions, **every diagnostic against source is emitted while this tree is in hand** (`CORE.md` §4.1).

---

## 1. The tree is the image of the grammar

**The tree has one node per production of `GRAMMAR.md` §9, named after that production, with one field per element the production admits.** A form the grammar accepts has a node; a form it rejects has none; adding a production adds a node in the same change. The node inventory derives from the grammar, and this document specifies the part the grammar leaves open (§2).

A production's **alternatives** are one node, discriminated by a field: `IfExpr` covers both the condition and the `if let` form, and a member access covers both `::` and `.`, because `GRAMMAR.md` §9 factors each as one production. Two distinct productions are two nodes, and a shape §9 does not derive has no node.

### 1.1 Relation to the abstract syntax of `STATICS.md` §2

`STATICS.md` §2 is a *reading* of this tree: the forms the typing rules quantify over, with every distinction no typing rule mentions dropped — grouping, positions, doc comments, the `::`/`.` flag, and the written form of a constructor. The three descriptions are layered, each losing what the next has no use for:

```
GRAMMAR.md §9   concrete syntax   — what the parser accepts
AST.md (this)   the tree          — §9's productions, plus §2's fidelity fields
STATICS.md §2   abstract syntax   — the tree, minus what no typing rule mentions
```

What `parse` preserves is fixed by §3.

### 1.2 Types in the tree are syntax

A type in this tree is an unresolved **type expression** — a name with arguments, a type variable, a reference, a function type, a tuple — mirroring `GRAMMAR.md` §9.2. `Mod.Name<args>` is a name that *resolves* to a type; module qualification and alias expansion are pending; a type variable is an identifier rather than a bound parameter.

Core instead annotates every node with the solved semantic type and carries no type syntax (`CORE.md` §2.2). Resolution from the one to the other happens in checking (`STATICS.md` §4) and is not reversible, which places it after this tree.

---

## 2. What every node carries beyond the grammar

### 2.1 Positions

**Every** node carries the source extent it covers, as a start and end position into the file it was parsed from. This is the only representation in the pipeline that carries positions, and it is why diagnostics are emitted here (`CORE.md` §4.1).

A node's extent **contains** the extents of all its children, and a sequence field's extents are non-decreasing. Every node an implementation produces carries a position: an unpositioned node cannot be reported against, and the defect surfaces as a diagnostic pointing at the start of the file.

### 2.2 Doc comments

A declaration carries its `///` documentation (`GRAMMAR.md` §2) as text, or nothing. Doc comments attach to declarations only. Ordinary comments are layout (§3).

### 2.3 Fidelity fields

The tree records distinctions that carry no meaning of their own and that a consumer of source must still see. Each is a field:

- **Transparent wrappers.** Grouping `( e )`, ascription `(e : τ)`, and `unsafe { … }` are nodes, each denoting its inner expression. Elaboration removes them (`CORE.md` §1.5).
- **Namespace.** Member access and member calls record whether they were written with `::` or with `.`. The two namespaces do not collide (`MODULES.md` §5), and this flag keeps a package member and a field of the same name apart before resolution.
- **Constructor form.** A constructor records whether it was written qualified `T.C`, contextual `.C`, or bare `C`; whether its payload was positional or record-form; and whether an empty payload was written `C` or `C()`.
- **Written-form flags.** Whether a block's final statement is its value (no trailing `;`), whether a slice literal or slice pattern has a trailing spread, whether a reference is `&` or `&mut`, and whether a `let` is `mut`.
- **Punning.** A record field or field pattern written as the shorthand `{ f }` is recorded as *punned*, an absent value. Elaboration expands it.

§3 decides what belongs in this list.

### 2.4 Literals are lexemes

A literal — in an expression, in a pattern, or as an import path — carries its **source text**, undecoded, together with its token kind. Escape decoding, raw strings, digit separators and radix prefixes are pending at this stage.

Core instead carries a decoded value and no source text (`CORE.md` §1.7), and decoding happens once, in elaboration. A construct that needs a raw lexeme — splitting a format literal at its interpolation holes, for instance — reads it here, since no consumer of core can.

---

## 3. The fidelity invariant

`parse` loses only **layout**: whitespace, indentation, line breaks, the position of a comment that is not a doc comment, and redundant delimiters the grammar does not distinguish. Everything else is recoverable from the tree.

Concretely, for any two source files accepted by `GRAMMAR.md` §9 that differ other than in layout, their trees differ. A distinction the grammar admits and this invariant would otherwise lose is therefore a field (§2.3).

> **Note.** The invariant stops short of requiring the source text to be reconstructible. rei has no formatter, so nothing round-trips through layout, and comment attachment and delimiter placement would enter the tree with no consumer.

This tree is pre-typing, and its well-formedness is §1's shape, §2.1's position discipline, and this invariant. Typing is `STATICS.md`, exhaustiveness is `STATICS.md` §9.2, and the structural conditions the grammar cannot express — a `use` with no continuation, or-pattern binding sets — are `GRAMMAR.md` §10 and `STATICS.md` §9.1.

---

## 4. Contracts

### 4.1 `parse` — the producer

```
parse : source → tree × diagnostics
```

1. **Total.** `parse` is defined on **every** input, including one that is not a rei program. It terminates and does not abort: malformed input yields diagnostics together with whatever tree was recovered. The language server parses incomplete text on every keystroke.
2. **Exactly the grammar.** `parse` accepts an input without diagnostics iff `GRAMMAR.md` §9 derives it.
3. **Fidelity.** Its output satisfies §1, §2 and §3.
4. **No resolution.** `parse` resolves nothing: not a name, not a module, not an alias, not a literal's value. Each such decision belongs to checking and elaboration, which hold the context to make it and to report it.

### 4.2 The consumers

- **Checking and elaboration** read the tree and produce core (`STATICS.md`, `DYNAMICS.md` §1, `CORE.md` §4.1). This is the consumer permitted to erase, and what it erases is fixed by `CORE.md` §1.5 and §2.2.
- **Editor tooling** reads the tree as written, which is what §2.3 serves.

A consumer requires only facts the tree carries. A fact a consumer needs belongs in §2.

---

## 5. Interchange form

The surface tree's interchange form is `INTERCHANGE.md`, with node names and field order taken from §1 — that is, from the grammar productions. The `spans` elision set (`INTERCHANGE.md` §2.1) applies to §2.1's position fields, and is the form used for reading a tree and for recorded expectations.

The laws of `INTERCHANGE.md` §1 make §3 and §4.1 testable: round-trip checks that positions are present on every node, and consumer invariance — with elaboration as the consumer — checks that the tree carries everything its consumers need.

---

## 6. Conformance obligations

An implementation conforms iff:

1. Its tree is the image of `GRAMMAR.md` §9 (§1), carries §2's fields, and satisfies §3.
2. `parse` discharges §4.1, totality included.
3. Its interchange form discharges `INTERCHANGE.md` §3, decoder included.
4. Facts keyed by surface syntax serve editor tooling only. The path to code generation runs through core (`CORE.md` §6).
