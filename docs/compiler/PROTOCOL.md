# rei — protocol laws and interchange form

> **Status: non-normative.** This is a toolchain design document, not part of the language specification. It defines what makes a rei representation a **protocol**, the laws one satisfies, and the form its values take when they leave the process that built them. Nothing here constrains what a rei program means; `docs/spec/` does that. `docs/compiler/IR.md` §2 and §6.5 are the companion rationale and status.

Three of rei's representations are **protocols**: a producer and a consumer meet at each, and neither knows the other.

| Protocol | Defined by | Producer → consumer |
|---|---|---|
| surface IR | `docs/spec/SURFACE_IR.md` | `parse` → checking, elaboration, editor tooling |
| core IR | `docs/spec/CORE_IR.md` | `elaborate` → `translate` |
| package interface | `docs/spec/MODULES.md` §8 | a compiled package → a downstream checker |

The laws of §1 and the form of §2 apply to each. They are what distinguishes a protocol from a data structure two phases happen to share: a shared structure can be *almost* decoupled — one pointer into another phase's state, one fact reached for out of band — and each such lapse is invisible locally. A protocol admits none of them, because each shows up as a failing law.

---

## 1. Laws

Let `enc` and `dec` be a protocol's encoder and decoder.

1. **Round-trip.** `dec ∘ enc = id` on well-formed values: the decoded value is *equal* to the original. Structural equality is therefore available, so a protocol value holds no pointer identity and no state belonging to another phase.
2. **Canonicity.** `enc ∘ dec = id` on well-formed encodings: a value has exactly one encoding, so encodings are comparable and usable as recorded expectations.
3. **Consumer invariance.** For every consumer `C` of the protocol, `C(dec(enc(M))) = C(M)`. A consumer depends only on what the form carries.

Law 1 establishes that a representation is a value rather than a view of its producer. Law 3 establishes **decoupling**: for core, `C` is `translate` and equality is byte-for-byte identical Go; for the surface IR, `C` is elaboration; for a package interface, `C` is a downstream checker.

> **Note.** The two failure modes of a layering are both caught by test rather than by review. A field holding a pointer into its producer's mutable state has no encoding, so law 1 fails. A fact a consumer needs but the form omits changes that consumer's output, so law 3 fails.

---

## 2. Form

The form is s-expression text: `(head element*)`, with symbol, string and integer atoms.

- **Derivation.** A node is written head-first, the head being the node's name and the elements its fields **in the canonical order that protocol's own document lists**. The encoding is a function of the node inventory, so changing a node changes the encoding in the same commit.
- **Fixed arity.** An absent optional field is written `#f`, so a form's arity is determined by its head alone.
- **Strings carry values.** A string atom is a decoded value. A field is source text only where its protocol's document states so (`docs/spec/SURFACE_IR.md` §2.4). Escapes are `\"` `\\` `\n` `\t` `\r` `\xNN`.

### 2.1 Elision

A form may be written with a declared **elision set**: field names written `#f` rather than emitted. An elided form is the full form with those atoms replaced, and a decoder yields a value equal to the original up to the elided fields. The laws of §1 are stated for the un-elided form.

One elision set is specified: **`spans`**, for source-position fields (`docs/spec/SURFACE_IR.md` §2.1). Positions dominate the size of a surface IR value and shift under every edit above them, so eliding them is what makes one readable and diffable against a recorded expectation.

---

## 3. Conformance obligations

For each protocol of the table above:

1. Both an encoder and a decoder exist.
2. The laws of §1 hold, and are tested.
3. One codec serves all three protocols. The form is defined here once, so a toolchain implements it once.
