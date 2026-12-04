package workspace

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// waitFor polls cond until it is true or the deadline elapses.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before deadline")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestSchedule_FinalVersionWins asserts that a burst of Schedule calls converges
// on the last text and publishes it.
func TestSchedule_FinalVersionWins(t *testing.T) {
	w := New()
	const uri = "file:///burst.rei"

	var mu sync.Mutex
	var last string
	onChecked := func(d *Document) {
		mu.Lock()
		last = d.Text
		mu.Unlock()
	}

	for i := range 50 {
		// Versions strictly increase so no edit is dropped as stale (F8).
		w.Schedule(uri, fmt.Sprintf("fn f%d() {}\n", i), int32(i+1), onChecked)
	}

	final := "fn f49() {}\n"
	waitFor(t, func() bool {
		doc, ok := w.Get(uri)
		return ok && doc.Text == final
	})
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return last == final
	})
}

// TestSchedule_Coalesces asserts a burst does NOT run one check per Schedule
// call: coalescing means the number of checks is strictly fewer than the number
// of edits (and at least the final one always runs).
func TestSchedule_Coalesces(t *testing.T) {
	w := New()
	const uri = "file:///coalesce.rei"

	var checks atomic.Int64
	onChecked := func(*Document) { checks.Add(1) }

	const n = 200
	for i := range n {
		w.Schedule(uri, fmt.Sprintf("fn f%d() {}\n", i), int32(i+1), onChecked)
	}

	final := fmt.Sprintf("fn f%d() {}\n", n-1)
	waitFor(t, func() bool {
		doc, ok := w.Get(uri)
		return ok && doc.Text == final
	})
	// Give any trailing worker a moment to settle, then assert coalescing.
	time.Sleep(20 * time.Millisecond)
	got := checks.Load()
	if got < 1 {
		t.Fatalf("expected at least one check, got %d", got)
	}
	if got >= n {
		t.Fatalf("expected coalescing (checks < %d edits), got %d", n, got)
	}
	t.Logf("coalesced %d edits into %d checks", n, got)
}

// TestScheduleAfterClose_NoStaleStore asserts that closing a document stops a
// pending re-check from resurrecting it in the docs map.
func TestScheduleAfterClose_NoStaleStore(t *testing.T) {
	w := New()
	const uri = "file:///closed.rei"

	w.Update(uri, "fn a() {}\n", 1)
	w.Schedule(uri, "fn b() {}\n", 2, nil)
	w.Close(uri)

	// After close, the doc must not reappear. Poll a short while to let any
	// in-flight drain finish, then assert it stays gone.
	time.Sleep(50 * time.Millisecond)
	if _, ok := w.Get(uri); ok {
		t.Fatal("closed document reappeared after a pending Schedule")
	}
}

// TestSchedule_DropsStaleVersion asserts a Schedule whose version is not strictly
// greater than the highest already seen is reported as dropped and never runs
// (F8). The synchronization is event-based: we await the accepted check's
// onChecked callback, then prove the stale one fired no further callback.
func TestSchedule_DropsStaleVersion(t *testing.T) {
	w := New()
	const uri = "file:///stale.rei"

	done := make(chan string, 4)
	onChecked := func(d *Document) { done <- d.Text }

	if !w.Schedule(uri, "fn newer() {}\n", 5, onChecked) {
		t.Fatal("Schedule(v5) should be accepted")
	}
	select {
	case got := <-done:
		if got != "fn newer() {}\n" {
			t.Fatalf("checked text = %q, want the v5 text", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("v5 check never completed")
	}

	// An equal or older version must be dropped without scheduling work.
	if w.Schedule(uri, "fn equal() {}\n", 5, onChecked) {
		t.Fatal("Schedule(v5) again should be dropped as stale")
	}
	if w.Schedule(uri, "fn older() {}\n", 3, onChecked) {
		t.Fatal("Schedule(v3) should be dropped as stale")
	}
	select {
	case got := <-done:
		t.Fatalf("a stale change unexpectedly ran a check: %q", got)
	case <-time.After(50 * time.Millisecond):
	}

	doc, ok := w.Get(uri)
	if !ok || doc.Text != "fn newer() {}\n" || doc.Version != 5 {
		t.Fatalf("stored doc = %+v, want the v5 text unchanged", doc)
	}
}

// TestUpdate_TracksVersion asserts Update records the document version and that a
// later stale Schedule is dropped against it.
func TestUpdate_TracksVersion(t *testing.T) {
	w := New()
	const uri = "file:///ver.rei"

	doc := w.Update(uri, "fn a() {}\n", 7)
	if doc.Version != 7 {
		t.Fatalf("doc.Version = %d, want 7", doc.Version)
	}
	if w.Schedule(uri, "fn b() {}\n", 7, nil) {
		t.Fatal("Schedule at the same version as Update should be dropped")
	}
	if !w.Schedule(uri, "fn c() {}\n", 8, nil) {
		t.Fatal("Schedule at a newer version than Update should be accepted")
	}
}

// TestSchedule_ConcurrentURIs exercises many URIs scheduled concurrently to
// surface races under -race; each must converge on its final text.
func TestSchedule_ConcurrentURIs(t *testing.T) {
	w := New()
	var wg sync.WaitGroup
	const uris = 8
	for u := range uris {
		wg.Add(1)
		go func(u int) {
			defer wg.Done()
			uri := fmt.Sprintf("file:///doc%d.rei", u)
			for i := range 30 {
				w.Schedule(uri, fmt.Sprintf("fn f%d_%d() {}\n", u, i), int32(i+1), nil)
			}
		}(u)
	}
	wg.Wait()

	for u := range uris {
		uri := fmt.Sprintf("file:///doc%d.rei", u)
		final := fmt.Sprintf("fn f%d_%d() {}\n", u, 29)
		waitFor(t, func() bool {
			doc, ok := w.Get(uri)
			return ok && doc.Text == final
		})
	}
}
