package compiler

import "testing"

var stepLibraryProgram = reiProgram{
	name: "step-library",
	src: `
import "rei.dev/std/step"

fn sum_to(n: Int) -> Int {
    step::iterate((0, 0), |state| {
        let (i, acc) = state;
        if i > n { step::Step::Done(acc) } else { step::Step::Continue((i + 1, acc + i)) }
    })
}

fn countdown(n: Int) -> Int {
    use i <- step::iterate(n);
    if i == 0 { step::Step::Done(7) } else { step::Step::Continue(i - 1) }
}

fn half(n: Int) -> Result<Int, String> {
    if n % 2 == 0 { Ok(n / 2) } else { Err("odd") }
}

fn halve(n: Int) -> Result<Int, String> {
    use state <- step::iterate((n, 0));
    let (k, steps) = state;
    if k == 1 {
        step::Step::Done(Ok(steps))
    } else {
        use h <- step::try(half(k));
        step::Step::Continue((h, steps + 1))
    }
}

fn first_gap(xs: Slice<Option<Int>>) -> Option<Int> {
    use i <- step::iterate(0);
    if i >= slice::len(xs) {
        step::Step::Done(Some(i))
    } else {
        use _ <- step::then(xs[i]);
        step::Step::Continue(i + 1)
    }
}

fn main() -> Unit {
    print_int(sum_to(10));
    print_int(countdown(100000000));
    print_int(match halve(64) { Ok(v) -> v, Err(_) -> -1 });
    print_int(match halve(48) { Ok(v) -> v, Err(_) -> -1 });
    print_int(match first_gap([Some(1), Some(2)]) { Some(v) -> v, None -> -1 });
    print_int(match first_gap([Some(1), None]) { Some(v) -> v, None -> -1 })
}
`,
	want: []string{"55", "7", "6", "-1", "2", "-1"},
}

func TestStepLibraryIteratesInConstantStack(t *testing.T) {
	stepLibraryProgram.run(t)
}
