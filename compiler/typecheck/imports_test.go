package typecheck

import (
	"strings"
	"testing"
)

// These tests invoke the Go toolchain (go/packages) to load stdlib packages.

func TestImportAndForeignCall(t *testing.T) {
	// strconv.Atoi returns (int, error); the compiler surfaces it nil-safely as
	// (Int, Option<Error>), and result.from_go folds that to a Result on demand.
	src := "import \"strconv\"\n" +
		"fn f(s: String) -> Result<Int, Error> { result::from_go(strconv::atoi(s)) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("foreign call to strconv::atoi errored: %s", got)
	}
}

func TestForeignNilSafeShape(t *testing.T) {
	// Without folding, (int, error) is the nil-safe raw tuple (Int, Option<Error>).
	src := "import \"strconv\"\n" +
		"fn f(s: String) -> (Int, Option<Error>) { strconv::atoi(s) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("strconv::atoi raw shape errored: %s", got)
	}
}

func TestForeignNameMapping(t *testing.T) {
	// A Go export's leading capital is lower-cased on import (ToUpper → toUpper).
	src := "import \"strings\"\nfn f(s: String) -> String { strings::toUpper(s) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("strings::toUpper errored: %s", got)
	}
}

func TestForeignErrorMarshaling(t *testing.T) {
	// strconv.Atoi surfaces as (Int, Option<Error>), so using it where a plain Int
	// is expected is a type error (the value must be destructured/folded first).
	src := "import \"strconv\"\nfn f(s: String) -> Int { strconv::atoi(s) }"
	if got := checkSrc(t, src); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a tuple/Int mismatch, got: %q", got)
	}
}

func TestUnknownForeignFunction(t *testing.T) {
	src := "import \"strconv\"\nfn f() -> Int { strconv::nope() }"
	if got := checkSrc(t, src); !strings.Contains(got, "no exported function") {
		t.Errorf("expected an unknown-foreign-function error, got: %q", got)
	}
}
