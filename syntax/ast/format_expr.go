package ast

import (
	"fmt"
	"strings"

	"rei.dev/shared/token"
)

// Expression and pattern formatting for `rei fmt`. fmtExpr parenthesizes a
// sub-expression only when the surrounding context binds tighter than it does,
// so the output round-trips through the parser.

// Precedence levels mirror GRAMMAR.md §8 (higher binds tighter).
const (
	precPipe    = 10
	precOr      = 20
	precAnd     = 30
	precCompare = 40
	precBitOr   = 50
	precBitXor  = 60
	precBitAnd  = 70
	precShift   = 80
	precAdd     = 90
	precMul     = 100
	precPrefix  = 110
	precPostfix = 120
	precAtom    = 130
)

func binPrec(op token.Kind) int {
	switch op {
	case token.PIPEGT:
		return precPipe
	case token.OROR:
		return precOr
	case token.ANDAND:
		return precAnd
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		return precCompare
	case token.PIPE:
		return precBitOr
	case token.CARET:
		return precBitXor
	case token.AMP:
		return precBitAnd
	case token.SHL, token.SHR:
		return precShift
	case token.PLUS, token.MINUS:
		return precAdd
	case token.STAR, token.SLASH, token.PERCENT:
		return precMul
	default:
		return precAtom
	}
}

// fmtExpr formats e, wrapping it in parentheses when the context requires at
// least minPrec but e binds looser.
func fmtExpr(e Expr, minPrec int) string {
	s, p := fmtExprPrec(e)
	if p < minPrec {
		return "(" + s + ")"
	}
	return s
}

func fmtExprPrec(e Expr) (string, int) {
	switch e := e.(type) {
	case *Ident:
		return e.Name, precAtom
	case *Literal:
		return litSrc(e), precAtom
	case *Paren:
		return fmtExpr(e.X, 0), precAtom
	case *Ascription:
		return "(" + fmtExpr(e.X, 0) + " : " + fmtType(e.Type) + ")", precAtom
	case *Downcast:
		return "as<" + fmtType(e.Type) + ">(" + fmtExpr(e.X, 0) + ")", precAtom
	case *TupleLit:
		if len(e.Elems) == 1 {
			// A 1-tuple needs the trailing comma so it does not re-parse as grouping.
			return "(" + fmtExpr(e.Elems[0], 0) + ",)", precAtom
		}
		return "(" + joinExprs(e.Elems) + ")", precAtom
	case *ListLit:
		s := "[" + joinExprs(e.Elems)
		if e.HasTail {
			if len(e.Elems) > 0 {
				s += ", "
			}
			s += ".." + fmtExpr(e.Tail, 0)
		}
		return s + "]", precAtom
	case *Unary:
		op := e.Op.String()
		if e.Op == token.AMP && e.Mut {
			op = "&mut "
		}
		return op + fmtExpr(e.X, precPrefix), precPrefix
	case *Binary:
		p := binPrec(e.Op)
		return fmtExpr(e.Left, p) + " " + e.Op.String() + " " + fmtExpr(e.Right, p+1), p
	case *Pipe:
		return fmtExpr(e.Left, precPipe) + " |> " + fmtExpr(e.Right, precPipe+1), precPipe
	case *Call:
		return fmtExpr(e.Fn, precPostfix) + "(" + joinExprs(e.Args) + ")", precPostfix
	case *Index:
		return fmtExpr(e.Recv, precPostfix) + "[" + fmtExpr(e.Index, 0) + "]", precPostfix
	case *FieldAccess:
		return fmtExpr(e.Recv, precPostfix) + "." + e.Name, precPostfix
	case *TupleField:
		return fmt.Sprintf("%s.%d", fmtExpr(e.Recv, precPostfix), e.Index), precPostfix
	case *MethodCall:
		return fmt.Sprintf("%s.%s(%s)", fmtExpr(e.Recv, precPostfix), e.Name, joinExprs(e.Args)), precPostfix
	case *Closure:
		return fmtClosure(e), precAtom
	case *Constructor:
		s := conPathSrc(e.Con)
		if e.Fields != nil {
			s += " { " + fmtFieldInits(e.Fields) + " }"
		} else if e.HasParens {
			s += "(" + joinExprs(e.Args) + ")"
		}
		return s, precPostfix
	case *RecordLit:
		return fmtTypeName(e.Type) + " { " + fmtFieldInits(e.Fields) + " }", precAtom
	case *RecordUpd:
		return "{ .." + fmtExpr(e.Base, 0) + ", " + fmtFieldInits(e.Fields) + " }", precAtom
	case *MatchExpr:
		var arms []string
		for _, a := range e.Arms {
			g := ""
			if a.Guard != nil {
				g = " if " + fmtExpr(a.Guard, 0)
			}
			arms = append(arms, fmtPattern(a.Pat)+g+" -> "+fmtExpr(a.Body, 0))
		}
		return "match " + fmtExpr(e.Scrutinee, 0) + " { " + strings.Join(arms, ", ") + " }", precAtom
	case *IfExpr:
		var b strings.Builder
		if e.LetExpr != nil {
			b.WriteString("if let " + fmtPattern(e.LetPat) + " = " + fmtExpr(e.LetExpr, 0))
		} else {
			b.WriteString("if " + fmtExpr(e.Cond, 0))
		}
		b.WriteString(" " + fmtBlockInline(e.Then))
		if e.Else != nil {
			b.WriteString(" else " + fmtExpr(e.Else, 0))
		}
		return b.String(), precAtom
	case *Block:
		return fmtBlockInline(e), precAtom
	case *UnsafeExpr:
		return "unsafe " + fmtBlockInline(e.Body), precAtom
	default:
		return "?", precAtom
	}
}

func fmtClosure(c *Closure) string {
	var ps []string
	for _, p := range c.Params {
		s := fmtPattern(p.Pat)
		if p.Type != nil {
			s += ": " + fmtType(p.Type)
		}
		ps = append(ps, s)
	}
	head := "|" + strings.Join(ps, ", ") + "|"
	if c.Result != nil {
		return head + " -> " + fmtType(c.Result) + " " + fmtBlockInline(c.Body.(*Block))
	}
	return head + " " + fmtExpr(c.Body, 0)
}

// fmtBlockInline renders a block on one line (used inside expressions).
func fmtBlockInline(b *Block) string {
	if b == nil || len(b.Stmts) == 0 {
		return "{}"
	}
	parts := make([]string, len(b.Stmts))
	for i, s := range b.Stmts {
		parts[i] = stmtInline(s)
	}
	return "{ " + strings.Join(parts, "; ") + " }"
}

func stmtInline(s Stmt) string {
	switch s := s.(type) {
	case *LetStmt:
		mut := ""
		if s.Mut {
			mut = "mut "
		}
		return "let " + mut + fmtPattern(s.Pat) + " = " + fmtExpr(s.Init, 0)
	case *UseStmt:
		ps := make([]string, len(s.Pats))
		for i, p := range s.Pats {
			ps[i] = fmtPattern(p)
		}
		return "use " + strings.Join(ps, ", ") + " <- " + fmtExpr(s.Call, 0)
	case *AssignStmt:
		return fmtExpr(s.LValue, 0) + " " + s.Op.String() + " " + fmtExpr(s.Value, 0)
	case *ExprStmt:
		return fmtExpr(s.X, 0)
	default:
		return "?"
	}
}

func joinExprs(es []Expr) string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = fmtExpr(e, 0)
	}
	return strings.Join(parts, ", ")
}

func fmtFieldInits(fs []*FieldInit) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		if f.Value == nil {
			parts[i] = f.Name
		} else {
			parts[i] = f.Name + ": " + fmtExpr(f.Value, 0)
		}
	}
	return strings.Join(parts, ", ")
}

// fmtFieldPats renders record/record-variant pattern fields: `name` (punning) or
// `name: pat`.
func fmtFieldPats(fps []*FieldPat) string {
	parts := make([]string, len(fps))
	for i, fp := range fps {
		if fp.Pat == nil {
			parts[i] = fp.Name
		} else {
			parts[i] = fp.Name + ": " + fmtPattern(fp.Pat)
		}
	}
	return strings.Join(parts, ", ")
}

func conPathSrc(c ConPath) string {
	switch {
	case c.Leading:
		return "." + c.Name
	case c.Type != nil:
		return fmtTypeName(*c.Type) + "." + c.Name
	default:
		return c.Name
	}
}

func litSrc(l *Literal) string {
	switch l.Kind {
	case token.TRUE:
		return "true"
	case token.FALSE:
		return "false"
	default:
		return l.Lit
	}
}

func fmtPattern(p Pattern) string {
	switch p := p.(type) {
	case *WildcardPat:
		return "_"
	case *LitPat:
		return p.Lit
	case *BindPat:
		return p.Name
	case *ConPat:
		s := conPathSrc(p.Con)
		if p.Fields != nil {
			s += " { " + fmtFieldPats(p.Fields) + " }"
		} else if len(p.Args) > 0 {
			parts := make([]string, len(p.Args))
			for i, a := range p.Args {
				parts[i] = fmtPattern(a)
			}
			s += "(" + strings.Join(parts, ", ") + ")"
		}
		return s
	case *RecordPat:
		return "{ " + fmtFieldPats(p.Fields) + " }"
	case *TuplePat:
		parts := make([]string, len(p.Elems))
		for i, e := range p.Elems {
			parts[i] = fmtPattern(e)
		}
		if len(parts) == 1 {
			// A 1-tuple pattern needs the trailing comma so it does not re-parse as grouping.
			return "(" + parts[0] + ",)"
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case *ListPat:
		parts := make([]string, 0, len(p.Elems)+1)
		for _, e := range p.Elems {
			parts = append(parts, fmtPattern(e))
		}
		if p.HasRest {
			parts = append(parts, ".."+p.Rest)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *OrPat:
		parts := make([]string, len(p.Alts))
		for i, a := range p.Alts {
			parts[i] = fmtPattern(a)
		}
		return strings.Join(parts, " | ")
	case *AsPat:
		return p.Name + " @ " + fmtPattern(p.Pat)
	default:
		return "?"
	}
}
