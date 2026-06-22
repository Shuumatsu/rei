package sema_test

import (
	"os"
	"path/filepath"
	"testing"

	"rei/internal/diag"
	"rei/internal/parser"
	"rei/internal/sema"
	"rei/internal/source"
)

// TestStdlibBootstraps checks that every rei standard-library module parses and
// type-checks on the bootstrap path (without the built-in prelude, which they
// define themselves). This is the M-B guarantee that the prelude is valid rei.
func TestStdlibBootstraps(t *testing.T) {
	for _, name := range []string{"option", "result"} {
		path := filepath.Join("..", "..", "std", name+".rei")
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		mod, pbag := parser.Parse(string(src))
		if pbag.HasErrors() {
			t.Fatalf("%s: parse errors:\n%s", path, diag.RenderAll(source.New(path, string(src)), pbag))
		}
		if _, _, bag := sema.CheckBootstrap(mod, nil); bag.HasErrors() {
			t.Fatalf("%s: check errors:\n%s", path, diag.RenderAll(source.New(path, string(src)), bag))
		}
	}
}
