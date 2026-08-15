package stdlib

import (
	"testing"

	"rei.dev/ir/surface"
)

// TestModulesParse checks the embedded prelude (option, result) loads from the
// //go:embed FS, parses without error (Modules panics on a parse error, so a
// non-panicking call is itself the assertion), and returns the modules in a
// deterministic, sorted order.
func TestModulesParse(t *testing.T) {
	mods := Modules()
	if len(mods) < 2 {
		t.Fatalf("expected at least the option and result modules, got %d", len(mods))
	}
	// Deterministic order: file stems sorted ascending.
	for i := 1; i < len(mods); i++ {
		if mods[i-1].Name >= mods[i].Name {
			t.Errorf("modules not in sorted order: %q before %q", mods[i-1].Name, mods[i].Name)
		}
	}
	// option sorts before result.
	if mods[0].Name != "option" {
		t.Errorf("first module = %q, want option", mods[0].Name)
	}
	for _, m := range mods {
		if m.AST == nil {
			t.Errorf("module %q has a nil AST", m.Name)
		}
	}
}

// byName indexes the parsed modules by their short name.
func byName(t *testing.T) map[string]Module {
	t.Helper()
	m := map[string]Module{}
	for _, mod := range Modules() {
		m[mod.Name] = mod
	}
	return m
}

// typeDecls / fnDecls collect declared type and function names from a module AST.
func typeDecls(m *surface.Module) map[string]*surface.TypeDecl {
	out := map[string]*surface.TypeDecl{}
	for _, d := range m.Decls {
		if td, ok := d.(*surface.TypeDecl); ok {
			out[td.Name] = td
		}
	}
	return out
}

func fnDecls(m *surface.Module) map[string]*surface.FnDecl {
	out := map[string]*surface.FnDecl{}
	for _, d := range m.Decls {
		if fd, ok := d.(*surface.FnDecl); ok {
			out[fd.Name] = fd
		}
	}
	return out
}

// TestOptionDecls checks the option module declares the Option type and the
// expected combinators, all public.
func TestOptionDecls(t *testing.T) {
	opt, ok := byName(t)["option"]
	if !ok {
		t.Fatal("no option module")
	}
	tys := typeDecls(opt.AST)
	if td, ok := tys["Option"]; !ok {
		t.Error("option module does not declare type Option")
	} else if !td.Pub {
		t.Error("Option type should be pub")
	}
	fns := fnDecls(opt.AST)
	for _, name := range []string{"map", "then", "or"} {
		fd, ok := fns[name]
		if !ok {
			t.Errorf("option module missing fn %q", name)
			continue
		}
		if !fd.Pub {
			t.Errorf("option.%s should be pub", name)
		}
		if fd.Body == nil {
			t.Errorf("option.%s has no body", name)
		}
	}
}

// TestResultDecls checks the result module declares the Result type and its
// combinators, all public.
func TestResultDecls(t *testing.T) {
	res, ok := byName(t)["result"]
	if !ok {
		t.Fatal("no result module")
	}
	tys := typeDecls(res.AST)
	if td, ok := tys["Result"]; !ok {
		t.Error("result module does not declare type Result")
	} else {
		if !td.Pub {
			t.Error("Result type should be pub")
		}
		if len(td.Params) != 2 {
			t.Errorf("Result should have 2 type params (a, e), got %d", len(td.Params))
		}
	}
	fns := fnDecls(res.AST)
	for _, name := range []string{"map", "try", "map_err"} {
		fd, ok := fns[name]
		if !ok {
			t.Errorf("result module missing fn %q", name)
			continue
		}
		if !fd.Pub {
			t.Errorf("result.%s should be pub", name)
		}
	}
}

// TestModulesDeterministic checks repeated calls return the same module names in
// the same order (no map-iteration nondeterminism in the loader).
func TestModulesDeterministic(t *testing.T) {
	first := Modules()
	for i := range 5 {
		again := Modules()
		if len(again) != len(first) {
			t.Fatalf("call %d returned %d modules, first returned %d", i, len(again), len(first))
		}
		for j := range first {
			if again[j].Name != first[j].Name {
				t.Errorf("call %d module[%d] = %q, first = %q", i, j, again[j].Name, first[j].Name)
			}
		}
	}
}
