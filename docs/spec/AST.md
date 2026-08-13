# rei — the surface tree

> **Status: normative.** This document is part of the rei language specification and
> defines the **surface tree**: the representation a rei implementation produces from source
> text and consumes to type-check, elaborate, and serve editor tooling. It specifies **rei
> v1**. Together with `GRAMMAR.md` (lexical and syntactic structure), `STATICS.md` (static
> semantics), `CORE.md` (the core representation), `INTERCHANGE.md` (the interchange form),
> `DYNAMICS.md` (dynamic semantics) and `MODULES.md` (the module system) it is the
> authoritative definition of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents are
> non-normative; where such a document disagrees with this specification, this
> specification governs.

rei has **two staged representations**, and both are contracts rather than implementation
details:

```
source ──parse──▶ surface tree ──elaborate──▶ core ──translate──▶ Go
                  AST.md (this)              CORE.md
```

They divide one job in two, and the division is the reason there are two:

| | surface tree | core |
|---|---|---|
| **Job** | **fidelity** — what was written | **uniformity** — what it means |
| Sugar | kept, all of it | none; the forms do not exist (`CORE.md` §1.5) |
| Positions | on every node (§2.1) | none |
| Types | *syntax*, unresolved (§1.2) | the solved semantic type language (`CORE.md` §2) |
| Well-formedness | fidelity and the grammar (§3) | a typing judgment (`CORE.md` §3) |
| Consumers | checking, elaboration, editor tooling | code generation only |

The surface tree exists because two consumers need source **as written**. Editor tooling
must answer about the program the programmer is looking at: go-to-definition on
`pkg::item` has to know it was a path and not a field, and hover and semantic tokens have
to see `|>`, `use` and a contextual `.C` rather than their expansions. Diagnostics have the
same requirement — a message must name `f $ x`, never its desugaring — and since core
carries no positions, **every diagnostic against source is emitted while this tree is still
in hand** (`CORE.md` §4.1).

Core exists for the opposite reason, and the two documents differ in length accordingly:
core's node set is a free choice about which distinctions to keep, so it must be given
outright, whereas this tree's node set is **determined** by the grammar (§1).

---

## 1. The tree is the image of the grammar

The node inventory is not specified here, because it is not independent. **The tree has one
node per production of `GRAMMAR.md` §9, named after that production, with one field per
element the production admits.** A form the grammar accepts therefore has a node, a form it
rejects has none, and adding a production adds a node in the same change.

A production's **alternatives** are one node, discriminated by a field — `IfExpr` has both
the condition and the `if let` form, and a member access has both `::` and `.` — because
that is what §9 factors as one production. What may not happen is the reverse: collapsing
two *productions* into one node, or admitting a shape §9 does not derive. Either fails to
conform even if the compiler built on it happens to work.

This is the whole of §1. It is why this document is short where `CORE.md` is long, and it
is the reason the grammar and the tree cannot drift apart: there is nothing here to keep in
sync, only a derivation to respect.

### 1.1 Relation to the abstract syntax of `STATICS.md` §2

`STATICS.md` §2 is **not** this tree. It is a *reading* of it: the forms the typing rules
quantify over, with every distinction no typing rule mentions dropped — grouping,
positions, doc comments, the `::`/`.` flag, and the written form of a constructor. The
three descriptions are therefore layered, each losing what the next has no use for:

```
GRAMMAR.md §9   concrete syntax   — what the parser accepts
AST.md (this)   the tree          — §9's productions, plus §2's fidelity fields
STATICS.md §2   abstract syntax   — the tree, minus what no typing rule mentions
```

Neither of the outer two may be read as a licence to drop a field from the tree: §2's
omissions are about the *typing rules'* reach, not about what `parse` must preserve (§3).

### 1.2 Types in the tree are syntax

A type in this tree is an unresolved **type expression** — a name with arguments, a type
variable, a reference, a function type, a tuple — mirroring `GRAMMAR.md` §9.2. It is not
the semantic type language of `STATICS.md` §2: `Mod.Name<args>` here is a name that
*resolves* to a type, module qualification and alias expansion have not happened, and a
type variable is an identifier rather than a bound parameter.

This is the sharpest structural difference from core, which carries no type syntax at all
and annotates every node with the solved semantic type instead (`CORE.md` §2.2). Resolution
from the one to the other happens in checking (`STATICS.md` §4) and is not reversible, which
is why it happens after this tree and not in it.

---

## 2. What every node carries beyond the grammar

§1 fixes the tree's shape. This section is the part the grammar does not determine, and is
therefore the substance of this document.

### 2.1 Positions

**Every** node carries the source extent it covers, as a start and end position into the
file it was parsed from. This is the only representation in the pipeline that carries
positions, and it is why diagnostics are emitted here (`CORE.md` §4.1).

A node's extent must **contain** the extents of all its children, and a sequence field's
extents must be non-decreasing. An implementation may not leave a position unset on a node
it produced: an unpositioned node cannot be reported against, and the defect surfaces as a
diagnostic pointing at the start of the file.

### 2.2 Doc comments

A declaration carries its `///` documentation (`GRAMMAR.md` §2) as text, or nothing. Doc
comments are attached to declarations only. Ordinary comments are **not** in the tree: they
are layout (§3).

### 2.3 Fidelity fields

The tree records distinctions that carry no meaning of their own but that a consumer of
source must still see. Each is a field, not an inference:

- **Transparent wrappers.** Grouping `( e )`, ascription `(e : τ)`, and `unsafe { … }` are
  nodes, though each denotes exactly its inner expression. Elaboration removes them
  (`CORE.md` §1.5); until then they are what the programmer wrote.
- **Namespace.** Member access and member calls record whether they were written with `::`
  or with `.`. The two namespaces do not collide (`MODULES.md` §5), so this flag is what
  keeps a package member and a field of the same name apart before resolution.
- **Constructor form.** A constructor records whether it was written qualified `T.C`,
  contextual `.C`, or bare `C`; whether its payload was positional or record-form; and
  whether an empty payload was written `C` or `C()`.
- **Written-form flags.** Whether a block's final statement is its value (no trailing
  `;`), whether a slice literal or slice pattern has a trailing spread, whether a
  reference is `&` or `&mut`, and whether a `let` is `mut`.
- **Punning.** A record field or field pattern written as the shorthand `{ f }` is recorded
  as *punned* — an absent value — not as the expansion `{ f: f }`. Elaboration expands it.

The test for whether something belongs here is §3, not taste.

### 2.4 Literals are lexemes

A literal — in an expression, in a pattern, or as an import path — carries its **source
text**, undecoded, together with its token kind. Escape decoding, raw strings, digit
separators and radix prefixes are therefore still pending at this stage.

This is the exact opposite of core, where a literal carries a decoded value and no source
text exists (`CORE.md` §1.7), and the two are right for the same reason: this tree's job is
what was written, core's is what it means. Decoding happens in elaboration, once. **No
consumer of core may reach back for a lexeme**, so a construct that needs one — splitting a
format literal at its interpolation holes, say — must do it while this tree is in hand.

---

## 3. The fidelity invariant

`parse` may lose only **layout**: whitespace, indentation, line breaks, the position of a
comment that is not a doc comment, and redundant delimiters the grammar does not
distinguish. Everything else is recoverable from the tree.

Concretely, for any two source files accepted by `GRAMMAR.md` §9 that differ other than in
layout, their trees differ. This is what makes §2.3's list a closed question rather than a
judgment call: a distinction the grammar admits and this invariant would otherwise lose
**must** be a field.

> **Note.** The invariant is deliberately weaker than "the source is reconstructible". rei
> has no formatter (a `rei fmt` was removed), so nothing needs to round-trip through layout,
> and requiring it would put comment attachment and delimiter placement in the tree for no
> consumer.

There is no typing judgment at this stage — the tree is pre-typing, and its well-formedness
is §1's shape, §2.1's position discipline, and this invariant. Everything a reader might
expect here instead lives where it can actually be decided: typing in `STATICS.md`,
exhaustiveness in `STATICS.md` §9.2, and the structural conditions the grammar cannot
express (a `use` with no continuation, or-pattern binding sets) in `GRAMMAR.md` §10 and
`STATICS.md` §9.1.

---

## 4. Contracts

### 4.1 `parse` — the producer

```
parse : source → tree × diagnostics
```

1. **Total.** `parse` is defined on **every** input, including one that is not a rei
   program. It never fails to terminate and never aborts: malformed input yields
   diagnostics and whatever tree could be recovered. This is a hard obligation because the
   language server parses incomplete text on every keystroke.
2. **Exactly the grammar.** `parse` accepts an input without diagnostics iff
   `GRAMMAR.md` §9 derives it.
3. **Fidelity.** Its output satisfies §1, §2 and §3.
4. **No resolution.** `parse` resolves nothing — not a name, not a module, not an alias,
   not a literal's value. Every such decision belongs to checking and elaboration, which
   have the context to make it and to report it.

### 4.2 The consumers

- **Checking and elaboration** read the tree and produce core (`STATICS.md`,
  `DYNAMICS.md` §1, `CORE.md` §4.1). This is the only consumer permitted to erase anything,
  and what it erases is fixed by `CORE.md` §1.5 and §2.2.
- **Editor tooling** reads the tree, and reads it *as written* — which is what §2.3
  exists for.

A consumer may not require a fact the tree does not carry. If it does, either the fact
belongs in §2 or the consumer is reaching into a phase that does not owe it anything.

---

## 5. Interchange form

The surface tree's interchange form is `INTERCHANGE.md`, with node names and field order taken from
§1 — that is, from the grammar productions. The `spans` elision set (`INTERCHANGE.md` §2.1)
applies to §2.1's position fields, and is the form intended for reading a tree and for
recorded expectations.

The laws of `INTERCHANGE.md` §1 are what make §3 and §4.1 testable rather than aspirational:
round-trip is how "positions are on every node" is checked, and consumer invariance — with
elaboration as the consumer — is how "the tree carries everything its consumers need" is
checked.

---

## 6. Conformance obligations

An implementation conforms iff:

1. Its tree is the image of `GRAMMAR.md` §9 (§1), carries §2's fields, and satisfies §3.
2. `parse` discharges §4.1, totality included.
3. Its interchange form discharges `INTERCHANGE.md` §3 — a decoder included, so that an encoder is
   not mistaken for an interchange form.
4. No consumer of core reaches back into this tree, and no representation of the program's
   meaning is maintained alongside it except as noted: a fact keyed by surface syntax is
   legitimate **only** for editor tooling, never on the path to code generation
   (`CORE.md` §6).
