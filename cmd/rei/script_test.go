package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
)

// TestMain lets testscript invoke this binary as the `rei` command inside .txtar
// scripts (the Go team's standard end-to-end CLI test harness).
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"rei": main,
	})
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		// `rei run` shells out to the Go toolchain, which needs a writable HOME
		// and build cache; testscript otherwise points HOME at a read-only path.
		Setup: func(env *testscript.Env) error {
			home := filepath.Join(env.WorkDir, ".home")
			if err := os.MkdirAll(home, 0o755); err != nil {
				return err
			}
			env.Setenv("HOME", home)
			env.Setenv("GOCACHE", filepath.Join(home, "go-build"))
			env.Setenv("GOPATH", filepath.Join(home, "go"))
			return nil
		},
	})
}
