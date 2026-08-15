# rei — the surface IR

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **surface IR**: the abstract syntax of rei as written. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

rei has two abstract syntaxes, and the language is defined across both:

```
source ──parse──▶ surface IR ──elaborate──▶ core IR ──translate──▶ Go
                  SURFACE_IR.md (this)      CORE_IR.md
```

They divide one job:

| | surface IR | core IR |
|---|---|---|
| **Holds** | **what was written** | **what it means** |
| Sugar | all of it | none (`CORE_IR.md` §1.5) |
| Types | *syntax*, unresolved (§1.2) | the solved semantic type language (`CORE_IR.md` §2) |
| Well-formedness | the grammar, plus §3 | a typing judgment (`CORE_IR.md` §3) |

The surface IR is where a rei program still has the shape its author gave it: `pkg::item` is a path rather than a projection, `|>` is a pipe rather than the call it becomes, `.C` has no owning type yet. Everything the language distinguishes syntactically survives here, and `ELABORATION.md` says what each becomes.

---

## 1. The tree is the image of the grammar

**The tree has one node per production of `SYNTAX.md` §9, named after that production, with one field per element the production admits.** A form the grammar accepts has a node; a form it rejects has none; adding a production adds a node in the same change.

A production's **alternatives** are one node, discriminated by a field: `IfExpr` covers both the condition and the `if let` form, and a member access covers both `::` and `.`, because `SYNTAX.md` §9 factors each as one production. Two distinct productions are two nodes, and a shape the grammar does not derive has no node.

### 1.1 Relation to the abstract syntax of `TYPING.md` §2

`TYPING.md` §2 is a *reading* of this tree: the forms the typing rules quantify over, with every distinction no typing rule mentions dropped — grouping, doc comments, the `::`/`.` flag, and the written form of a constructor. The three descriptions are layered, each losing what the next has no use for:

```
SYNTAX.md §9          concrete syntax   — what the parser accepts
SURFACE_IR.md (this)  the tree          — §9's productions, plus §2's fidelity fields
TYPING.md §2          abstract syntax   — the tree, minus what no typing rule mentions
```

### 1.2 Types in the tree are syntax

A type here is an unresolved **type expression** — a name with arguments, a type variable, a reference, a function type, a tuple — mirroring `SYNTAX.md` §9.2. `Mod::Name<args>` is a name that *resolves* to a type; module qualification and alias expansion are pending; a type variable is an identifier rather than a bound parameter.

Core instead annotates every node with the solved semantic type and carries no type syntax (`CORE_IR.md` §2.2). Resolution from the one to the other is checking (`TYPING.md` §4), and it is not reversible, which is why it happens after this tree and not during parsing.

---

## 2. What every node carries beyond the grammar

### 2.1 Source extents

Every node carries the source extent it covers. A node's extent contains the extents of all its children, and a sequence field's extents are non-decreasing. This is the only representation in the pipeline that is positioned, which is why every diagnostic a rei program can provoke is reported against this one: a message names `f $ x`, not its expansion.

### 2.2 Doc comments

A declaration carries its `///` documentation (`SYNTAX.md` §2) as text, or nothing. Doc comments attach to declarations only. Ordinary comments are layout (§3).

### 2.3 Fidelity fields

The grammar admits distinctions that no typing rule mentions and that elaboration erases. They are recorded here, because §3 requires that two programs written differently be represented differently:

- **Transparent wrappers.** Grouping `( e )`, ascription `(e : τ)`, and `unsafe { … }` are nodes, each denoting its inner expression.
- **Namespace.** Member access and member calls record whether they were written with `::` or with `.`. The two namespaces do not collide (`MODULES.md` §5), and this flag keeps a package member and a field of the same name apart before resolution.
- **Constructor form.** A constructor records whether it was written qualified `T::C`, contextual `.C`, or bare `C`; whether its payload was positional or record-form; and whether an empty payload was written `C` or `C()`.
- **Written-form flags.** Whether a block's final statement is its value (no trailing `;`), whether a slice literal or slice pattern has a trailing spread, whether a reference is `&` or `&mut`, and whether a `let` is `mut`.
- **Punning.** A record field or field pattern written as the shorthand `{ f }` is recorded as *punned*, an absent value.

What each becomes is `ELABORATION.md` §3.

### 2.4 Literals are lexemes

A literal — in an expression, in a pattern, or as an import path — carries its **source text**, undecoded, together with its kind: integer, float, string, byte, boolean, or unit. Escape decoding, raw strings, digit separators and radix prefixes are pending.

The kind is one of those six, not whatever a tokenizer called the lexeme. An operator is likewise named by its production in `SYNTAX.md` §8. A tokenization is one way to reach this tree and the tree does not record which one was used, so a second implementation conforms by producing the same nodes rather than by reproducing the same token set.

Core instead carries a decoded value and no source text (`CORE_IR.md` §1.7), and decoding happens once, in elaboration (`ELABORATION.md` §6.3). A construct whose meaning depends on the raw lexeme — splitting a format literal at its interpolation holes — reads it here, since no consumer of core can.

---

## 3. Program identity

`parse` loses only **layout**: whitespace, indentation, line breaks, the position of a comment that is not a doc comment, and redundant delimiters the grammar does not distinguish.

Concretely, for any two source files accepted by `SYNTAX.md` §9 that differ other than in layout, their trees differ. A distinction the grammar admits and this invariant would otherwise lose is therefore a field (§2.3). Layout carries no meaning in rei: newlines are insignificant (`SYNTAX.md` §7c), so two programs that differ only in it are the same program.

> **Note.** The invariant stops short of requiring the source text to be reconstructible. rei has no formatter, so nothing round-trips through layout, and comment attachment and delimiter placement would enter the tree with no consumer.

This tree is pre-typing. Its well-formedness is §1's shape and this invariant; typing is `TYPING.md`, exhaustiveness is `TYPING.md` §9.2, and the structural conditions the grammar cannot express are `SYNTAX.md` §11.
