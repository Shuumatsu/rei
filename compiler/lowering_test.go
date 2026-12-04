package compiler

import (
	"os"
	"path/filepath"
	"testing"
)

func testdataProgram(t *testing.T, name string, want ...string) reiProgram {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("backend", "codegen", "testdata", "codegen", name+".rei"))
	if err != nil {
		t.Fatal(err)
	}
	return reiProgram{name: name, src: string(src), want: want}
}

func loweringPrograms(t *testing.T) []reiProgram {
	t.Helper()
	return []reiProgram{
		testdataProgram(t, "letshadow", "2", "5", "11", "2", "12", "42"),
		testdataProgram(t, "selfref", "7", "7", "14", "14", "14", "2", "1", "1"),
		testdataProgram(t, "matchbind", "9", "empty", "named", "1"),
	}
}

func TestLoweringPrograms(t *testing.T) {
	for _, prog := range loweringPrograms(t) {
		prog.run(t)
	}
}
