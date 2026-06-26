package server

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/workspace"
)

func TestHover_NameAndLiteralOnly(t *testing.T) {
	// Columns: f(0) n(1) ' '(2) t(3)..e(7) '('(8) n(9) ':'(10) ' ' I(12)..t(14)
	//          ')'(15) ' ' -(17) >(18) ' ' I(20)..t(22) ' ' {(24) ' ' n(26) ' '
	//          +(28) ' ' n(30) ' ' }(32)
	const src = "fn twice(n: Int) -> Int { n + n }\n"
	doc := workspace.New().Update("file:///h.rei", src)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check (Info populated)")
	}
	hov := func(col uint32) *protocol.Hover {
		h, err := (&Server{}).hover(context.Background(), doc, protocol.Position{Line: 0, Character: col})
		if err != nil {
			t.Fatalf("hover error at col %d: %v", col, err)
		}
		return h
	}

	// A variable use reports its type.
	if h := hov(26); h == nil {
		t.Error("expected a hover on the variable `n` at col 26")
	} else if mc, ok := h.Contents.(*protocol.MarkupContent); !ok || !strings.Contains(mc.Value, "Int") {
		t.Errorf("expected `n` hover to mention Int, got %#v", h.Contents)
	}

	// Keywords, operators, and brackets must not surface the enclosing
	// expression's type (the bug: `match`/`{`/`*` reporting `Int`).
	for _, col := range []uint32{0 /* fn */, 24 /* { */, 28 /* + */} {
		if h := hov(col); h != nil {
			t.Errorf("expected no hover at col %d (non-name token), got %#v", col, h.Contents)
		}
	}
}

func TestHover_NotOnBinderOrAnnotation(t *testing.T) {
	// Regression: hovering the `let` binder or the type annotation must NOT fall
	// through to the enclosing block's type (the reported `Unit` bug).
	// line 1 = "  let x: Int = 5": x binder at col 6, Int annotation at col 9.
	// line 2 = "  print_int(x)":   use of x at col 12.
	const src = "fn f() -> Unit {\n  let x: Int = 5\n  print_int(x)\n}\n"
	doc := workspace.New().Update("file:///h3.rei", src)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check")
	}
	at := func(line, col uint32) *protocol.Hover {
		h, err := (&Server{}).hover(context.Background(), doc, protocol.Position{Line: line, Character: col})
		if err != nil {
			t.Fatalf("hover error: %v", err)
		}
		return h
	}
	if h := at(1, 6); h != nil {
		t.Errorf("expected no hover on the `let` binder x, got %#v", h.Contents)
	}
	if h := at(1, 9); h != nil {
		t.Errorf("expected no hover on the type annotation Int, got %#v", h.Contents)
	}
	if h := at(2, 12); h == nil {
		t.Error("expected a hover on the use of x")
	} else if mc, ok := h.Contents.(*protocol.MarkupContent); !ok || !strings.Contains(mc.Value, "Int") {
		t.Errorf("expected x-use hover to mention Int, got %#v", h.Contents)
	}
}

func TestHover_OnSelfReceiver(t *testing.T) {
	// `self` lexes as a keyword but is a leaf value expression: hovering it must
	// still report the receiver's type (regression guard for the hover gate).
	const src = "type Box = MkBox(Int)\nimpl Box { fn get(&self) -> Int { match self { .MkBox(v) -> v } } }\n"
	doc := workspace.New().Update("file:///h2.rei", src)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check")
	}
	line := strings.Split(src, "\n")[1]
	col := uint32(strings.Index(line, "match self") + len("match "))
	h, err := (&Server{}).hover(context.Background(), doc, protocol.Position{Line: 1, Character: col})
	if err != nil {
		t.Fatalf("hover error: %v", err)
	}
	if h == nil {
		t.Fatalf("expected a hover on `self` at line 1 col %d", col)
	}
	if mc, ok := h.Contents.(*protocol.MarkupContent); !ok || !strings.Contains(mc.Value, "Box") {
		t.Errorf("expected `self` hover to mention Box, got %#v", h.Contents)
	}
}
