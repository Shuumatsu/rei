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
