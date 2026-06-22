package sema

import (
	"strings"
	"testing"

	"rei/internal/stdlib"
)

// TestDReiRoundTrip serializes a real module interface (the option prelude) to
// .d.rei and back, and checks the re-serialization is identical — the M-C
// interchange must preserve a module's exported types and signatures.
func TestDReiRoundTrip(t *testing.T) {
	var optAST = stdlib.Modules()[0].AST // "option" sorts first
	_, iface, bag := CheckBootstrap(optAST, nil)
	if bag.HasErrors() {
		t.Fatal("option failed to bootstrap")
	}
	iface.GoImportPath = "rei.dev/std/option"
	iface.GoPkgName = "option"

	text := EmitDRei(iface)
	for _, want := range []string{"(module", "(adt Option", "(variant Some", "(variant None", "(fn map", "(fn then", "(fn or"} {
		if !strings.Contains(text, want) {
			t.Errorf(".d.rei missing %q in:\n%s", want, text)
		}
	}

	back, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v", err)
	}
	if back.GoImportPath != iface.GoImportPath || back.GoPkgName != iface.GoPkgName {
		t.Errorf("binding not preserved: %q %q", back.GoImportPath, back.GoPkgName)
	}
	if len(back.Funcs) != len(iface.Funcs) || back.ADTs["Option"] == nil {
		t.Errorf("interface not preserved: %d funcs, Option=%v", len(back.Funcs), back.ADTs["Option"])
	}
	if text2 := EmitDRei(back); text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}
