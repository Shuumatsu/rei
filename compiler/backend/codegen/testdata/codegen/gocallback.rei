import "sync"

fn work() -> Unit { print_string("work") }

fn make_worker(tag: String) -> fn() -> Unit {
    || print_string(tag)
}

fn spawn(wg: &mut sync::WaitGroup, f: fn() -> Unit) -> Unit {
    wg.go(f)
}

fn main() -> Unit {
    let mut wg = sync::WaitGroup {};
    wg.go(work);
    wg.go(|| {
        let tag = "closure";
        print_string(tag)
    });
    wg.go(make_worker("made"));
    spawn(&mut wg, work);
    let mut job = work;
    wg.go(job);
    job = make_worker("reassigned");
    wg.go(job);
    let waited = wg.wait();
    let once = sync::onceFunc(work);
    once();
    once();
    waited
}
