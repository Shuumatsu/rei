pub type BinOp =
    | Add | Sub | Mul | Quo | Rem
    | Eq | Ne | Lt | Le | Gt | Ge
    | And | Or
    | BitAnd | BitOr | BitXor | Shl | Shr
    | PipeOp | Dollar derive(Eq)

pub type UnOp = Neg | Not | Deref | Ref derive(Eq)

pub type AssignOp =
    | Assign | AddAssign | SubAssign | MulAssign | QuoAssign | RemAssign
    | AndAssign | OrAssign | XorAssign | ShlAssign | ShrAssign derive(Eq)

pub type LitKind = LitInt | LitFloat | LitString | LitByte | LitBool | LitUnit derive(Eq)

pub type Assoc = AssocNone | AssocLeft | AssocRight derive(Eq)

pub type OpInfo = { prec: Int, assoc: Assoc } derive(Eq)

pub fn bin_op_str(op: BinOp) -> String {
    match op {
        .Add -> "+", .Sub -> "-", .Mul -> "*", .Quo -> "/", .Rem -> "%",
        .Eq -> "==", .Ne -> "!=", .Lt -> "<", .Le -> "<=", .Gt -> ">", .Ge -> ">=",
        .And -> "&&", .Or -> "||",
        .BitAnd -> "&", .BitOr -> "|", .BitXor -> "^", .Shl -> "<<", .Shr -> ">>",
        .PipeOp -> "|>", .Dollar -> "$"
    }
}

pub fn un_op_str(op: UnOp) -> String {
    match op {
        .Neg -> "-", .Not -> "!", .Deref -> "*", .Ref -> "&"
    }
}

pub fn assign_op_str(op: AssignOp) -> String {
    match op {
        .Assign -> "=", .AddAssign -> "+=", .SubAssign -> "-=",
        .MulAssign -> "*=", .QuoAssign -> "/=", .RemAssign -> "%=",
        .AndAssign -> "&=", .OrAssign -> "|=", .XorAssign -> "^=",
        .ShlAssign -> "<<=", .ShrAssign -> ">>="
    }
}

pub fn compound_bin_op(op: AssignOp) -> Option<BinOp> {
    match op {
        .AddAssign -> Some(BinOp::Add),
        .SubAssign -> Some(BinOp::Sub),
        .MulAssign -> Some(BinOp::Mul),
        .QuoAssign -> Some(BinOp::Quo),
        .RemAssign -> Some(BinOp::Rem),
        .AndAssign -> Some(BinOp::BitAnd),
        .OrAssign -> Some(BinOp::BitOr),
        .XorAssign -> Some(BinOp::BitXor),
        .ShlAssign -> Some(BinOp::Shl),
        .ShrAssign -> Some(BinOp::Shr),
        .Assign -> None
    }
}

pub fn lit_kind_str(k: LitKind) -> String {
    match k {
        .LitInt -> "int", .LitFloat -> "float", .LitString -> "str",
        .LitByte -> "byte", .LitBool -> "bool", .LitUnit -> "unit"
    }
}

pub fn bin_op_info(op: BinOp) -> OpInfo {
    match op {
        .Dollar -> OpInfo { prec: 5, assoc: Assoc::AssocRight },
        .PipeOp -> OpInfo { prec: 10, assoc: Assoc::AssocLeft },
        .Or -> OpInfo { prec: 20, assoc: Assoc::AssocLeft },
        .And -> OpInfo { prec: 30, assoc: Assoc::AssocLeft },
        .Eq | .Ne | .Lt | .Gt | .Le | .Ge -> OpInfo { prec: 40, assoc: Assoc::AssocNone },
        .BitOr -> OpInfo { prec: 50, assoc: Assoc::AssocLeft },
        .BitXor -> OpInfo { prec: 60, assoc: Assoc::AssocLeft },
        .BitAnd -> OpInfo { prec: 70, assoc: Assoc::AssocLeft },
        .Shl | .Shr -> OpInfo { prec: 80, assoc: Assoc::AssocLeft },
        .Add | .Sub -> OpInfo { prec: 90, assoc: Assoc::AssocLeft },
        .Mul | .Quo | .Rem -> OpInfo { prec: 100, assoc: Assoc::AssocLeft }
    }
}
