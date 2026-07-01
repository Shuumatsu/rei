// External surface of the core package (MODULES.md §6.1): re-export every core
// type so consumers (e.g. the codegen package) can name and destructure them.
pub using Symbol = core::Symbol
pub using SymbolKind = core::SymbolKind
pub using ConRef = core::ConRef
pub using LitKind = core::LitKind
pub using BinOp = core::BinOp
pub using UnOp = core::UnOp
pub using Param = core::Param
pub using Expr = core::Expr
pub using ExprKind = core::ExprKind
pub using MatchArm = core::MatchArm
pub using FieldInit = core::FieldInit
pub using Block = core::Block
pub using Stmt = core::Stmt
pub using Pattern = core::Pattern
pub using PatternKind = core::PatternKind
pub using FieldPat = core::FieldPat
pub using TypeParam = core::TypeParam
pub using Receiver = core::Receiver
pub using Module = core::Module
pub using Import = core::Import
pub using Decl = core::Decl
pub using TypeBody = core::TypeBody
pub using Variant = core::Variant
pub using Field = core::Field
pub using MethodSig = core::MethodSig
pub using Method = core::Method
