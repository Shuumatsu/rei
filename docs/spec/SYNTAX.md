# rei — lexical structure and concrete syntax

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **lexical structure and concrete syntax** of **rei v1**: the token language, lexical and syntactic disambiguation rules, operator precedence, and the context-free grammar accepted by `parse`.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

This document defines how a rei program is written; `SURFACE_IR.md` defines the abstract syntax tree `parse` constructs from it. Each production of §9 maps directly to its corresponding surface IR node (`SURFACE_IR.md` §1).

**Grammar notation.** Terminals are written in `"quotes"`; `( )` groups; `*` denotes zero-or-more; `+` denotes one-or-more; `?` denotes optional; `|` denotes alternation. The literal pipe token is written `"|"`.

---

## 1. Source text

- Source text is UTF-8 encoded, stored in files with the `.rei` extension.
- Horizontal space (`' '`, `'\t'`), carriage return (`'\r'`), and newline (`'\n'`) separate tokens and carry zero syntactic weight (§7c), except line-adjacency for `///` doc comments (§2).
- Statements inside blocks are terminated by `;` (§7c).

---

## 2. Comments

```
// line comment, to end of line
/* block comment, /* nestable */ */
/// doc comment (attached to the immediately following declaration)
```

Block comments nest to arbitrary depth; an unclosed block comment is a lexical error.

Line comments starting with exactly three slashes (`///`; four or more slashes `////...` form an ordinary line comment) are **doc comments**. A contiguous run of `///` lines whose final line sits on the line immediately preceding a declaration (`FnDecl`, `TypeDecl`, `UsingDecl`, `InterfaceDecl`, `ImplDecl`) attaches to that declaration (`SURFACE_IR.md` §2.2). Any intervening blank line or ordinary comment detaches the run.

---

## 3. Identifiers and case discipline

Identifiers consist of ASCII letters, ASCII digits, and `_`:

```
asciiLetter := "a".."z" | "A".."Z"
asciiDigit  := "0".."9"
ident       := (asciiLetter | "_") (asciiLetter | asciiDigit | "_")*
lowerIdent  := ("a".."z" | "_") (asciiLetter | asciiDigit | "_")*
UpperIdent  := ("A".."Z") (asciiLetter | asciiDigit | "_")*
```

Leading capitalization partitions names statically across namespaces:

- **Type position:** `lowerIdent` denotes a **type variable** (`a`, `k`, `acc`), or a module qualifier before `::` (`geom::Shape`); `UpperIdent` denotes a **concrete type, declared type, interface, or type constructor** (`Int`, `User`, `Slice`, `Option`).
- **Value and pattern position:** `lowerIdent` denotes a **local binding, parameter, function, method, field, or module qualifier**; `UpperIdent` denotes a **variant constructor** or **type qualifier**.

Capitalization is enforced by the grammar (§9). Visibility is governed independently by `pub` and `package.rei` (`MODULES.md` §6).

> **Note.** Enforced capitalization makes the single compile-time path operator `::` unambiguous across modules, types, variants, and functions (§7d).

---

## 4. Keywords

Active keywords in rei v1:

```
pub  fn  type  interface  impl  derive  where  let  mut  use  using
match  if  else  import  as  self  true  false  unsafe
```

Reserved keywords — recognized by the lexer and rejected as identifiers with a dedicated diagnostic:

```
union  while  for  in  break  continue  return  loop  trait  mod  test
```

> **Note.** Structured control flow in v1 consists of `if`, `match`, value-producing blocks (§7c), recursion, and `use` (§10). Iteration is recursion: a self call in tail position executes in constant stack space (`CODEGEN.md` §4.5), and `step::iterate` (`PRELUDE.md` §5.3) runs a step function in constant stack space.

Predeclared types (`Int`, `Int8`..`Uint64`, `Float`, `Float32`, `String`, `Bool`, `Byte`, `Unit`, `Dynamic`, `Slice`, `Map`, `Chan`, `Option`, `Result`, `Error`), bare constructors (`Some`, `None`, `Ok`, `Err`), prelude namespaces (`option`, `result`, `slice`, `map`, `chan`, `debug`), and built-in functions (`print_int`, `print_string`) are ordinary identifiers defined in `PRELUDE.md` and may be shadowed.

---

## 5. Literals

```
dec       := "0" | ("1".."9") ("_"? ("0".."9"))*
hex       := hexDigit ("_"? hexDigit)*
oct       := ("0".."7") ("_"? ("0".."7"))*
bin       := ("0" | "1") ("_"? ("0" | "1"))*

IntLit    := dec | ("0x" | "0X") hex | ("0o" | "0O") oct | ("0b" | "0B") bin
FloatLit  := dec "." ("0".."9") ("_"? ("0".."9"))* exp? | dec exp
exp       := ("e" | "E") ("+" | "-")? ("0".."9") ("_"? ("0".."9"))*

StringLit := '"' (stringChar | escape)* '"'
RawString := 'r"' rawChar* '"' | "r" "#"+ '"' rawChar* '"' "#"+    // matching '#' count
ByteLit   := "'" (byteChar | escape) "'"
escape    := "\n" | "\t" | "\r" | "\0" | "\\" | '\"' | "\'" | "\u{" hexDigit+ "}"

BoolLit   := "true" | "false"
UnitLit   := "(" ")"
```

- **Digit separators (`_`):** Permitted strictly between two valid digits of the active radix; leading, trailing, or consecutive underscores are lexical errors.
- **Octal clarity:** Multi-digit decimal literals start with `1`..`9`; a leading-zero multi-digit integer such as `0755` is a lexical error (octal is written `0o755`).
- **String and byte escapes:** `\u{HEX}` decodes a Unicode scalar value into UTF-8. A `ByteLit` must decode to a single byte (`0x00`..`0xFF`).
- **Raw strings:** `r"..."` and `r#"..."#` (with an equal count of `#` characters opening and closing) preserve every character verbatim with zero escape processing.

Lexemes are preserved raw in the surface IR (`SURFACE_IR.md` §2.4) and decoded to values during elaboration (`ELABORATION.md` §6.2).

---

## 6. Operators and punctuation

Single-character tokens:

```
(  )  {  }  [  ]  ,  .  :  ;  @  +  -  *  /  %  !  &  ^  |  <  >  =  $
```

Multi-character tokens (scanned greedily via maximal munch):

```
->  <-  |>  ..  ..=  ::
==  !=  <=  >=  &&  ||  <<  >>
+=  -=  *=  /=  %=  &=  |=  ^=  <<=  >>=
```

`->` appears in function types, function/method headers, closure return annotations, and `match` arms. `<-` appears in `use` statements. `::` is the compile-time path operator (§7d).

---

## 7. Disambiguation rules

### 7a. `<` and closing `>` in types vs. expressions

- **Type position:** `<` opens a type-argument or type-parameter list. When the parser expects a closing `>` in type position and encounters a glued `>>`, `>=`, or `>>=`, it consumes one `>` and leaves `>`, `=`, or `>=` at the current stream position without mutating the underlying token slice. Nested applications such as `Slice<Option<Int>>` therefore close cleanly.
- **Expression position:** `<` is the binary less-than operator (with one keyword-led exception: `as<T>(e)`, §9.4). Type arguments at call sites are inferred or supplied via type ascription `(e : τ)`.

### 7b. Closures (`|` and `||`)

- At the start of an expression, `|` opens a closure parameter list closed by the matching `|`, and `||` opens a zero-parameter closure.
- Closure parameters use primary patterns (`§9.5`, excluding top-level `|` or-patterns unless parenthesized), keeping the closing `|` unambiguous.
- In infix position, `|` is bitwise-or and `||` is logical-or.
- A closure with `-> Type` takes a `Block` body: `|x| -> Int { x * x }`. Otherwise its body is parsed as an expression at binding power 0, extending rightward to the enclosing delimiter (`)`, `]`, `}`) or `,`.

### 7c. Statement termination (`;`)

Inside `{ ... }`, `;` terminates a statement. When a block ends with an expression without a trailing `;`, that expression is the block's result value; when a block is empty, ends with `;`, or ends with a non-expression statement, the block's result type is `Unit`.

Top-level declarations and `interface`/`impl` members are self-delimiting (`pub`, `fn`, `type`, `using`, `interface`, `impl`, `import`), with optional trailing `;` accepted. `match` arms are `,`-separated with optional trailing `,`.

### 7d. Paths (`::`), value projection (`.`), and constructors

rei separates compile-time namespace resolution (`::`) from runtime value access (`.`):

- **Compile-time paths (`::`):**
  - `pkg::item` or `stem::item` (`lowerIdent :: lowerIdent`) resolves an imported package's or sibling file's function or constant (`MODULES.md` §5).
  - `pkg::Type` or `stem::Type` (`lowerIdent :: UpperIdent`) names a qualified type in type position, a record literal head `pkg::Type { ... }`, or a qualified constructor prefix `pkg::Type::Variant`.
  - `Type::Variant` or `pkg::Type::Variant` (`TypeName :: UpperIdent`) names an ADT variant constructor. Applied (`Shape::Circle(r)` or `Shape::Rect { width, height }`), it constructs the variant; unapplied on a payload variant (`Shape::Circle`), it denotes the constructor function `fn(...) -> Shape`; on a niladic variant (`Color::Red`), it denotes the variant value.
  - `Type::member` (`UpperIdent :: lowerIdent` on a local type) names an associated function (`Counter::start(0)`) or a method in uniform function call / value form (`Counter::get(c)`, `Counter::get`; `TYPING.md` §7).
- **Runtime projection (`.`):** `e.f` accesses a record or struct field, `e.0` accesses a tuple slot, and `e.m(ā)` invokes a method with automatic receiver referencing/dereferencing (`TYPING.md` §10, `ELABORATION.md` §5.1).
- **Contextual and bare constructors:** A leading `.Variant` resolves its owning ADT from the expected type (`let c: Color = .Red`). Unqualified `Variant` constructors are restricted to the four prelude constructors `Some`, `None`, `Ok`, `Err` (`PRELUDE.md` §2.1).

### 7e. Tuple projection (`.0` and `.0.1`)

`e.0` projects the zero-indexed component of a tuple. In chained tuple projection `t.0.1`, the lexer scans `0.1` after the first `.` as a single `FloatLit`. When `.` in postfix position is followed by a `FloatLit` consisting strictly of `digits "." digits` (no exponent, no `_`), the parser splits it into two sequential `TupleField` projections.

### 7f. Struct-literal suppression in control-flow heads

To keep `{` unambiguous where a block follows an expression, bare `TypeName { ... }` record literals and `ConPath { ... }` record-variant constructors are suppressed in four head positions:

1. the condition of `if Cond { ... }`;
2. the scrutinee of `if let Pat = Scrutinee { ... }`;
3. the scrutinee of `match Scrutinee { ... }`;
4. the guard of a match arm `Pat if Guard -> ...`.

Entering any parenthesized `( ... )`, bracketed `[ ... ]`, or braced `{ ... }` sub-expression re-enables bare brace literals (`if (Point { x: 1, y: 2 }).x > 0 { ... }`). Record updates `{ ..base, f: v }` begin with `{ ..` and are valid in every expression position.

---

## 8. Operator precedence and associativity

Ordered from tightest binding (1) to loosest (16):

| Level | Form / Operators | Associativity | Role |
|---|---|---|---|
| 1 | literals, identifiers, `mod::Type`, `.Variant`, `(…)`, `[…]`, `{…}` | — | atoms |
| 2 | `e(…)`, `e[i]`, `e[lo..hi]`, `e.f`, `e.0`, `e.m(…)`, `e::m`, `e::m(…)` | left | postfix chains |
| 3 | `-` `!` `*` `&` `&mut` | right (prefix) | unary prefix |
| 4 | `*` `/` `%` | left | multiplicative |
| 5 | `+` `-` | left | additive |
| 6 | `<<` `>>` | left | bit shifts |
| 7 | `&` | left | bitwise AND |
| 8 | `^` | left | bitwise XOR |
| 9 | `\|` | left | bitwise OR |
| 10 | `==` `!=` `<` `>` `<=` `>=` | non-associative | comparison (chaining requires parens) |
| 11 | `&&` | left | logical AND |
| 12 | `\|\|` | left | logical OR |
| 13 | `\|>` | left | pipeline (`x \|> f(a)` ⇝ `f(x, a)`) |
| 14 | `$` | right | low-precedence application (`f $ x` ⇝ `f(x)`) |
| 15 | `=` `+=` `-=` `*=` `/=` `%=` `&=` `\|=` `^=` `<<=` `>>=` | — (statement) | place assignment (§9.3) |
| 16 | `\|…\| body`, `\|\| body` | — (prefix) | closure, body extends right (§7b) |

---

## 9. Grammar (EBNF)

### 9.1 Modules and declarations

```
Module        := (Import ";"*)* (Decl ";"*)*

Import        := "import" StringLit ("as" lowerIdent)?

Decl          := "pub"? (FnDecl | TypeDecl | UsingDecl | InterfaceDecl | ImplDecl)

FnDecl        := "fn" lowerIdent "(" ParamList? ")" "->" Type WhereClause? Block
ParamList     := Param ("," Param)* ","?
Param         := lowerIdent ":" Type

TypeDecl      := "type" UpperIdent TypeParams? WhereClause? "=" TypeBody DeriveClause?
TypeBody      := RecordBody | SumBody | Type
SumBody       := "|"? Variant ("|" Variant)*
Variant       := UpperIdent (PosPayload | RecordBody)?
PosPayload    := "(" (Type ("," Type)* ","?)? ")"
RecordBody    := "{" (Field ("," Field)* ","?)? "}"
Field         := lowerIdent ":" Type
DeriveClause  := "derive" "(" (UpperIdent ("," UpperIdent)* ","?)? ")"

UsingDecl     := "using" UpperIdent TypeParams? "=" Type
               | "using" lowerIdent "=" Expr

InterfaceDecl := "interface" UpperIdent TypeParams? (":" ConstraintList)? "{" (MethodSig ";"*)* "}"
ConstraintList:= ConstraintRef ("+" ConstraintRef)*
MethodSig     := "fn" lowerIdent "(" Receiver ("," Param)* ","? ")" "->" Type
Receiver      := "self" | "&" "self" | "&" "mut" "self"

ImplDecl      := "impl" TypeName TypeParams? "{" (Method ";"*)* "}"
Method        := "pub"? "fn" lowerIdent "(" MethodParams? ")" "->" Type Block
MethodParams  := Receiver ("," Param)* ","?
               | ParamList

TypeParams    := "<" (lowerIdent ("," lowerIdent)* ","?)? ">"
WhereClause   := "where" Bound ("," Bound)*
Bound         := lowerIdent ":" ConstraintList
ConstraintRef := TypeName TypeArgs?
TypeName      := (lowerIdent "::")? UpperIdent
TypeArgs      := "<" Type ("," Type)* ">"
```

**`TypeBody` disambiguation:** After `=`, `{` selects `RecordBody`. A leading `|`, an `UpperIdent` followed immediately by `(` or `{`, or an `UpperIdent` followed by a top-level `|` before the declaration ends selects `SumBody`. All remaining right-hand sides parse as `Type` (`AliasBody` in `SURFACE_IR.md` §1).

**`UsingDecl`:** Uppercase `using Name<ā> = Type` declares a transparent type alias (`MODULES.md` §6.2); lowercase `using name = path` declares a value re-export (`MODULES.md` §6.2).

**`FnDecl`, `InterfaceDecl`, and `ImplDecl`:**
- Free function type parameters are introduced implicitly by `lowerIdent` occurrences in parameter types, result types, and `where` clauses (`TYPING.md` §11).
- Interface methods require a `self` receiver and mention exclusively the interface's own `TypeParams`.
- `impl` blocks attach methods (`self`, `&self`, `&mut self`) and associated functions (omitted receiver) to a record or sum type declared in the same module. `impl` `TypeParams` positionally rename the owner type's parameters. An `impl` method may additionally introduce unbounded method-level type variables (`TYPING.md` §7, `CODEGEN.md` §3).

### 9.2 Types

```
Type          := RefType | FnType | TupleType | ParenType | NamedType | VarType
RefType       := "&" "mut"? Type
FnType        := "fn" "(" (Type ("," Type)* ","?)? ")" "->" Type
TupleType     := "(" Type "," (Type ("," Type)* ","?)? ")"
ParenType     := "(" Type ")"
NamedType     := TypeName TypeArgs?
VarType       := lowerIdent
```

A 1-tuple type requires a trailing comma `(T,)`; `(T)` groups `T`. Type variables have kind `*` (higher-kinded applications `a<T>` are excluded by `NamedType`).

### 9.3 Statements and blocks

```
Block         := "{" (Stmt ";"+)* Stmt? "}"

Stmt          := LetStmt | UseStmt | AssignStmt | ExprStmt
LetStmt       := "let" "mut"? Pattern (":" Type)? "=" Expr
UseStmt       := "use" Pattern ("," Pattern)* "<-" Expr
AssignStmt    := LValue AssignOp Expr
ExprStmt      := Expr

LValue        := "*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*
AssignOp      := "=" | "+=" | "-=" | "*=" | "/=" | "%=" | "&=" | "|=" | "^=" | "<<=" | ">>="
```

The parser enforces the syntactic `LValue` shape on the left-hand side of every `AssignOp`: an identifier (optionally prefixed by one `*` dereference) followed by zero or more `.field` or `[index]` projections.

### 9.4 Expressions

Expressions combine prefix/closure forms, atoms, postfix chains, and binary operators per §8:

```
Expr          := BinaryOrPipeExpr

Closure       := ("||" | "|" (ClParam ("," ClParam)* ","?)? "|") ("->" Type Block | Expr)
ClParam       := PrimaryPat (":" Type)?

Atom          := Literal | Ident | "self" | Constructor | RecordLit | RecordUpd
               | ParenOrTuple | SliceLit | Block | IfExpr | MatchExpr | UnsafeExpr | Downcast

Literal       := IntLit | FloatLit | StringLit | RawString | ByteLit | BoolLit | UnitLit
ParenOrTuple  := "(" ")"                                        // UnitLit
               | "(" Expr ")"                                   // Paren
               | "(" Expr ":" Type ")"                          // Ascription
               | "(" Expr "," (Expr ("," Expr)* ","?)? ")"      // TupleLit

SliceLit      := "[" (Expr ("," Expr)*)? (","? ".." Expr)? ","? "]"

Constructor   := ConPath (("(" ArgList? ")") | FieldBlock)?     // FieldBlock subject to §7f
ConPath       := TypeName "::" UpperIdent
               | "." UpperIdent
               | UpperIdent

RecordLit     := TypeName FieldBlock                            // subject to §7f
RecordUpd     := "{" ".." Expr ("," FieldInit)* ","? "}"
FieldBlock    := "{" (FieldInit ("," FieldInit)* ","?)? "}"
FieldInit     := lowerIdent (":" Expr)?                         // omitted `: Expr` puns `lowerIdent`
ArgList       := Expr ("," Expr)* ","?

IfExpr        := "if" Expr Block ("else" (IfExpr | Block))?
               | "if" "let" Pattern "=" Expr Block ("else" (IfExpr | Block))?

MatchExpr     := "match" Expr "{" (MatchArm ("," MatchArm)* ","?)? "}"
MatchArm      := Pattern ("if" Expr)? "->" Expr

UnsafeExpr    := "unsafe" Block
Downcast      := "as" "<" Type ">" "(" Expr ")"
```

Postfix chains (level 2):

```
Postfix       := Atom PostfixOp*
PostfixOp     := "(" ArgList? ")"                               // Call
               | "[" Expr "]"                                   // Index
               | "[" Expr? (".." | "..=") Expr? "]"             // SliceExpr
               | "." lowerIdent "(" ArgList? ")"                // MethodCall (Path = false)
               | "." lowerIdent                                 // FieldAccess (Path = false)
               | "." IntLit                                     // TupleField (§7e)
               | "::" lowerIdent "(" ArgList? ")"               // MethodCall (Path = true)
               | "::" lowerIdent                                // FieldAccess (Path = true)
```

### 9.5 Patterns

```
Pattern       := PrimaryPat ("|" PrimaryPat)*                   // OrPat when 2+ alternatives

PrimaryPat    := "_"                                            // WildcardPat
               | PatLiteral                                     // LitPat
               | lowerIdent "@" PrimaryPat                      // AsPat
               | lowerIdent                                     // BindPat
               | ConPath (("(" PatList? ")") | RecordPat)?      // ConPat
               | RecordPat                                      // RecordPat
               | "(" Pattern ")"                                // grouping
               | "(" Pattern "," (Pattern ("," Pattern)* ","?)? ")" // TuplePat
               | "[" (Pattern ("," Pattern)*)? (","? ".." lowerIdent?)? ","? "]" // SlicePat

PatLiteral    := "-"? (IntLit | FloatLit) | StringLit | RawString | ByteLit | BoolLit
PatList       := Pattern ("," Pattern)* ","?
RecordPat     := "{" (FieldPat ("," FieldPat)* ","?)? "}"
FieldPat      := lowerIdent (":" Pattern)?                      // omitted `: Pattern` puns `lowerIdent`
```

`_` is a wildcard pattern that binds zero names and may appear repeatedly. An identifier prefixed with `_` (such as `_unused`) is a regular `BindPat`.

---

## 10. `use` — continuation syntax and structural requirements

```
UseStmt := "use" Pattern ("," Pattern)* "<-" Expr
```

`use p₁, …, pₙ <- call` captures the remaining statements of its enclosing `Block` as a trailing closure passed to `call` (`ELABORATION.md` §4):

1. A `use` statement must be followed by at least one statement or final expression in its enclosing block; a trailing `use` with an empty continuation is a static error.
2. `call` must accept a trailing function argument `fn(τ₁, …, τₙ) -> β`. The continuation has result type `β`, and the result type of `call` applied to it unifies with the enclosing block's result type.

---

## 11. Context-sensitive well-formedness on patterns

Beyond the context-free productions of §9, static checking (`TYPING.md` §9.1) enforces:

- every alternative of an `OrPat` (`p₁ | p₂`) binds the exact same set of variable names at unifying types;
- variable binders within a single conjunction pattern (tuple, constructor, record, slice, or `as` pattern) are pairwise distinct.
