# rei — interchange form and protocol laws

> **Status: normative.** This document is part of the rei language specification. It defines
> the laws a rei **protocol** must satisfy and the form its values take when they leave the
> process that built them. It specifies **rei v1**. Together with `GRAMMAR.md`, `AST.md`,
> `STATICS.md`, `CORE.md`, `DYNAMICS.md` and `MODULES.md` it is the authoritative definition
> of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents are
> non-normative; where such a document disagrees with this specification, this specification
> governs.

Three of rei's representations are **protocols** — a producer and a consumer meet at each,
and neither may know the other:

| Protocol | Defined by | Producer → consumer |
|---|---|---|
| surface tree | `AST.md` | `parse` → checking, elaboration, editor tooling |
| core | `CORE.md` | `elaborate` → `translate` |
| package interface | `MODULES.md` §8 | a compiled package → a downstream checker |

Their laws are the same, so they are stated here once rather than three times.

---

## 1. Laws

Let `enc` and `dec` be a protocol's encoder and decoder.

1. **Round-trip.** `dec ∘ enc = id` on well-formed values — the decoded value is *equal* to
   the original, not merely equivalent. Structural equality must therefore be available,
   which means a protocol value may hold no pointer identity and no state belonging to
   another phase.
2. **Canonicity.** `enc ∘ dec = id` on well-formed encodings: a value has exactly one
   encoding, so encodings may be compared and used as recorded expectations.
3. **Consumer invariance.** For every consumer `C` of the protocol,
   `C(dec(enc(M))) = C(M)`. A consumer may depend on nothing the form does not carry.

Law 1 is the test for the two properties that make a representation a value rather than a
view of its producer. Law 3 is the test for **decoupling**, and is why this document exists:
for core, `C` is `translate` and equality is byte-for-byte identical Go (`CORE.md` §4.2); for
the surface tree, `C` is elaboration; for a package interface, `C` is a downstream checker.

> **Note.** Together the laws close off the ways a layering is claimed to be decoupled
> without being so. A field holding a pointer into its producer's mutable state cannot be
> encoded at all, so law 1 fails; a fact a consumer needs but the form omits changes that
> consumer's output, so law 3 fails. Neither survives a test, so neither has to be argued
> in review.

---

## 2. Form

The form is ordinary s-expression text — `(head element*)`, with symbol, string and integer
atoms — so only what is **not** conventional is specified here:

- **Derivation.** A node is written head-first, the head being the node's name and the
  elements its fields **in the canonical order that protocol's own document lists**. The
  encoding is thus a function of the node inventory: changing a node changes the encoding,
  visibly, in the same commit. There is no separate schema to keep in sync.
- **Fixed arity.** An absent optional field is written `#f` rather than omitted, so a form's
  arity is determined by its head alone.
- **Strings carry values.** A string atom is a decoded value, not source text, except where
  a protocol's document states that a field *is* a lexeme (`AST.md` §2.4). Escapes are
  `\"` `\\` `\n` `\t` `\r` `\xNN`.

### 2.1 Elision

A form may be written with a declared **elision set**: field names written `#f` rather than
emitted. An elided form is exactly the full form with those atoms replaced — not a second
encoding — and a decoder yields a value equal to the original up to the elided fields. The
laws of §1 are stated for the un-elided form.

One elision set is specified: **`spans`**, for source-position fields (`AST.md` §2.1). It
exists because positions dominate the size of a surface tree and shift under every edit
above them, which defeats both uses a text form is otherwise good for — reading a tree, and
diffing one against a recorded expectation.

---

## 3. Conformance obligations

For each protocol of the table above:

1. Both an encoder and a decoder exist. An encoder alone is a debugging aid, not an
   interchange form, and discharges none of §1.
2. The laws of §1 hold, and are tested rather than asserted.
3. One codec serves all three protocols. The form is defined here exactly once, so more than
   one implementation of it in a toolchain is a defect in that toolchain.
