package xapi

import (
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"
)

// keyFill returns the first verification byte of the key in use.
func keyFill(g *txGen) byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.key.keyBytes[0]
}

// mustGen returns the gen of the key that makes the next id.
func mustGen(t *testing.T, g *txGen) int {
	t.Helper()
	_, gen, err := g.TransactionID("GET", "/p")
	if err != nil {
		t.Fatalf("TransactionID: %v", err)
	}
	return gen
}

// rebuildGen returns a generator whose home page carries the verification fill
// in *fill and fails while *fail is set.
func rebuildGen() (*txGen, *int, *time.Time, *byte, *bool) {
	fill, fail := byte(0), false
	g, calls, clock := countingGen(func() (string, error) {
		if fail {
			return "", errors.New("http 503")
		}
		return synthHomeKey(fill), nil
	})
	return g, calls, clock, &fill, &fail
}

// pastGap builds the first key and moves the clock past the gap that follows
// it, so the next refusal may rebuild at once. It returns the key's gen.
func pastGap(t *testing.T, g *txGen, clock *time.Time) int {
	t.Helper()
	gen := mustGen(t, g)
	*clock = clock.Add(txRetryAfter)
	return gen
}

// TestRebuildRightAfterTheFirstBuildWaits checks a refusal just after the first
// build loads nothing: that key is new, so the gap counts from it as well.
func TestRebuildRightAfterTheFirstBuildWaits(t *testing.T) {
	g, calls, _, _, _ := rebuildGen()
	if g.Rebuild(mustGen(t, g)) || *calls != 1 {
		t.Errorf("home loads %d; want no rebuild inside the gap after the first build", *calls)
	}
}

// TestRebuildSwapsInANewKey checks a refused id makes the generator load the
// home page again and use the key it now carries.
func TestRebuildSwapsInANewKey(t *testing.T) {
	g, calls, clock, fill, _ := rebuildGen()
	first := pastGap(t, g, clock)
	*fill = 16
	if !g.Rebuild(first) {
		t.Fatal("Rebuild: want a new key")
	}
	if gen := mustGen(t, g); gen == first || keyFill(g) != 16 || *calls != 2 {
		t.Errorf("gen %d (was %d), key fill %d, home loads %d; want a new gen, fill 16, 2 loads", gen, first, keyFill(g), *calls)
	}
}

// TestRebuildKeepsTheKeyWhenTheBuildFails checks a failed rebuild leaves the
// working key in place, so ids are still made, and reports no new key.
func TestRebuildKeepsTheKeyWhenTheBuildFails(t *testing.T) {
	g, calls, clock, _, fail := rebuildGen()
	first := pastGap(t, g, clock)
	*fail = true
	if g.Rebuild(first) || *calls != 2 {
		t.Fatal("Rebuild with a failing home page: want false")
	}
	if gen := mustGen(t, g); gen != first || keyFill(g) != 0 {
		t.Errorf("gen %d, key fill %d; want the old gen %d and fill 0", gen, keyFill(g), first)
	}
}

// TestRebuildWaitsBetweenBuilds checks rebuilds run at most once per
// txRetryAfter, counted from the last attempt even when it failed, so 404s
// that a stale key did not cause do not load the home page on every request.
func TestRebuildWaitsBetweenBuilds(t *testing.T) {
	g, calls, clock, _, fail := rebuildGen()
	gen := pastGap(t, g, clock)
	*fail = true
	if g.Rebuild(gen) || *calls != 2 {
		t.Fatalf("failed rebuild: home loads %d, want 2", *calls)
	}
	*fail = false
	*clock = clock.Add(txRetryAfter - time.Second)
	if g.Rebuild(gen) || *calls != 2 {
		t.Fatalf("inside the gap: home loads %d, want no new load", *calls)
	}
	*clock = clock.Add(2 * time.Second)
	if !g.Rebuild(gen) || *calls != 3 {
		t.Errorf("after the gap: home loads %d, want a rebuild and 3 loads", *calls)
	}
}

// TestRebuildOnceForManyRefusals checks callers that hold an id of a key that
// was already replaced get the new key without another build.
func TestRebuildOnceForManyRefusals(t *testing.T) {
	g, calls, clock, _, _ := rebuildGen()
	gen := pastGap(t, g, clock)
	for i := range 3 {
		if !g.Rebuild(gen) {
			t.Fatalf("caller %d: want a newer key", i)
		}
	}
	if *calls != 2 {
		t.Errorf("home loads %d, want 2 (one build, one rebuild)", *calls)
	}
}

// TestPinnedTransactionIDNeverRebuilds checks a configured id carries gen 0 and
// that gen 0 rebuilds nothing, since a pinned value has no key behind it.
func TestPinnedTransactionIDNeverRebuilds(t *testing.T) {
	g, calls, clock, _, _ := rebuildGen()
	pastGap(t, g, clock) // a key exists and the gap is over, so only the gen-0 rule can stop a rebuild
	s := &Session{txID: "pinned", gen: g}
	id, gen, err := s.transactionID("GET", "/p")
	if err != nil || id != "pinned" || gen != 0 {
		t.Fatalf("got %q, gen %d, err %v; want the pinned id and gen 0", id, gen, err)
	}
	if s.rebuildTransactionKey(gen) || *calls != 1 {
		t.Errorf("home loads %d; want no rebuild for a pinned id", *calls)
	}
}

// TestRebuildRacesWithIDs runs id generation and rebuilds together; run it with
// -race to check every key read and swap holds the lock.
func TestRebuildRacesWithIDs(t *testing.T) {
	g, _, clock, _, _ := rebuildGen()
	pastGap(t, g, clock) // so one rebuild runs while the other goroutines make ids
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				_, gen, err := g.TransactionID("GET", "/p")
				if err != nil {
					t.Errorf("TransactionID: %v", err)
					return
				}
				g.Rebuild(gen)
			}
		})
	}
	wg.Wait()
}

// blockedRebuild returns a generator with a built key whose next home load
// signals entered and then waits for release, and the count of home loads.
func blockedRebuild(t *testing.T) (*txGen, int, chan struct{}, chan struct{}, *int) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	loads := 0
	g, _, clock := countingGen(func() (string, error) {
		loads++
		if loads > 1 {
			close(entered)
			<-release
		}
		return synthHomeKey(16), nil
	})
	gen := pastGap(t, g, clock)
	return g, gen, entered, release, &loads
}

// TestIDsFlowWhileARebuildRuns checks ids from the current key are still made
// while a rebuild waits on the home page, so one slow page load does not stall
// every request.
func TestIDsFlowWhileARebuildRuns(t *testing.T) {
	g, gen, entered, release, _ := blockedRebuild(t)
	done := make(chan bool)
	go func() { done <- g.Rebuild(gen) }()
	<-entered
	got := make(chan int)
	go func() {
		_, n, err := g.TransactionID("GET", "/p")
		if err != nil {
			t.Errorf("TransactionID: %v", err)
		}
		got <- n
	}()
	select {
	case n := <-got:
		if n != gen {
			t.Errorf("id from gen %d during the rebuild, want the current gen %d", n, gen)
		}
	case <-time.After(2 * time.Second):
		t.Error("TransactionID blocked while the rebuild loaded the home page")
	}
	close(release)
	if !<-done {
		t.Error("Rebuild: want a new key")
	}
}

// TestRefusalDuringARebuildWaitsForIt checks a caller refused while a rebuild
// runs waits for that rebuild and gets its key, instead of starting another or
// giving up.
func TestRefusalDuringARebuildWaitsForIt(t *testing.T) {
	g, gen, entered, release, loads := blockedRebuild(t)
	first, second := make(chan bool), make(chan bool)
	go func() { first <- g.Rebuild(gen) }()
	<-entered
	go func() { second <- g.Rebuild(gen) }()
	close(release)
	if !<-first || !<-second || *loads != 2 {
		t.Errorf("home loads %d; want both callers to get the new key from one rebuild (2 loads)", *loads)
	}
}

// keySends scripts the replies of sendWithKeyRetry's send and counts calls.
type keySends struct {
	replies  []error
	sends    int
	rebuilds []int
	newKey   bool
	unsigned bool // the request carried no generated id (gen 0)
}

func (k *keySends) send() (map[string]any, int, error) {
	err := k.replies[k.sends]
	k.sends++
	gen := 1
	if k.unsigned {
		gen = 0
	}
	return map[string]any{"try": k.sends}, gen, err
}

func (k *keySends) rebuild(gen int) bool {
	k.rebuilds = append(k.rebuilds, gen)
	return k.newKey
}

var refused = &UpstreamError{Op: "SearchTimeline", Status: http.StatusNotFound}

// TestReadIsSentAgainWithANewKey checks a read refused with 404 asks for a new
// key and is sent once more, returning the second reply.
func TestReadIsSentAgainWithANewKey(t *testing.T) {
	k := &keySends{replies: []error{refused, nil}, newKey: true}
	payload, err := sendWithKeyRetry(k.send, k.rebuild, true)
	if err != nil || k.sends != 2 || payload["try"] != 2 || len(k.rebuilds) != 1 || k.rebuilds[0] != 1 {
		t.Errorf("err %v, sends %d, payload %v, rebuilds %v; want the second reply after one rebuild of gen 1", err, k.sends, payload, k.rebuilds)
	}
}

// TestWriteIsNotSentAgain checks a refused write still gets a new key for the
// next call but is not repeated, since a 404 does not prove it was not done.
func TestWriteIsNotSentAgain(t *testing.T) {
	k := &keySends{replies: []error{refused, nil}, newKey: true}
	_, err := sendWithKeyRetry(k.send, k.rebuild, false)
	if !errors.Is(err, refused) || k.sends != 1 || len(k.rebuilds) != 1 {
		t.Errorf("err %v, sends %d, rebuilds %v; want the 404, one send and one rebuild", err, k.sends, k.rebuilds)
	}
}

// TestNoNewKeyNoRetry checks a read is not repeated when no newer key came
// (rebuild too soon or failed): the first 404 is returned.
func TestNoNewKeyNoRetry(t *testing.T) {
	k := &keySends{replies: []error{refused, nil}}
	_, err := sendWithKeyRetry(k.send, k.rebuild, true)
	if !errors.Is(err, refused) || k.sends != 1 {
		t.Errorf("err %v, sends %d; want the 404 and one send", err, k.sends)
	}
}

// TestOtherErrorsAskForNoKey checks a reply other than 404 rebuilds nothing.
func TestOtherErrorsAskForNoKey(t *testing.T) {
	limited := &UpstreamError{Op: "SearchTimeline", Status: http.StatusTooManyRequests}
	k := &keySends{replies: []error{limited}, newKey: true}
	_, err := sendWithKeyRetry(k.send, k.rebuild, true)
	if !errors.Is(err, limited) || k.sends != 1 || len(k.rebuilds) != 0 {
		t.Errorf("err %v, sends %d, rebuilds %v; want the 429, one send, no rebuild", err, k.sends, k.rebuilds)
	}
}

// TestUnsignedRequestAsksForNoKey checks a 404 to a request that carried no
// generated id (a pinned or absent one) rebuilds nothing and is not repeated.
func TestUnsignedRequestAsksForNoKey(t *testing.T) {
	k := &keySends{replies: []error{refused, nil}, newKey: true, unsigned: true}
	_, err := sendWithKeyRetry(k.send, k.rebuild, true)
	if !errors.Is(err, refused) || k.sends != 1 || len(k.rebuilds) != 0 {
		t.Errorf("err %v, sends %d, rebuilds %v; want the 404, one send, no rebuild", err, k.sends, k.rebuilds)
	}
}

// TestIsReadOp checks GET ops and the POST timelines count as reads, and other
// POST ops as writes.
func TestIsReadOp(t *testing.T) {
	cases := []struct {
		op     string
		method string
		read   bool
	}{
		{"SearchTimeline", http.MethodGet, true},
		{"HomeTimeline", http.MethodPost, true},
		{"HomeLatestTimeline", http.MethodPost, true},
		{"CreateTweet", http.MethodPost, false},
		{"CreateBookmark", http.MethodPost, false},
	}
	for _, c := range cases {
		if got := isReadOp(OpSpec{Method: c.method}, c.op); got != c.read {
			t.Errorf("isReadOp(%s %s) = %v, want %v", c.method, c.op, got, c.read)
		}
	}
}
