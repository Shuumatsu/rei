package typecheck_test

import (
	"testing"

	"rei.dev/compiler/stdlib"
	"rei.dev/compiler/typing/typecheck"
)

// TestStdlibBootstraps checks that every rei standard-library module type-checks
// on the bootstrap path (without the built-in prelude, which they define
// themselves). This is the M-B guarantee that the rei-authored prelude is valid;
// it is also what loadPrelude relies on at compiler startup.
func TestStdlibBootstraps(t *testing.T) {
	mods := stdlib.Modules()
	if len(mods) == 0 {
		t.Fatal("no stdlib modules found")
	}
	for _, m := range mods {
		if _, _, bag := typecheck.CheckBootstrap(m.AST, nil); bag.HasErrors() {
			t.Errorf("stdlib module %q has %d type error(s)", m.Name, bag.Count())
		}
	}
}
