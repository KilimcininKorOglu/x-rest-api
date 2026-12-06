package xapi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// synthHome is a minimal home page with every input the key build reads: the
// verification key (48 zero bytes, so frame 0 and row 0 are selected), the
// ondemand.s chunk index and hash, and four loading-x-anim frames whose path
// row carries the 11 numbers the animation needs. The first 9 characters of
// the path are skipped by the parser.
func synthHome() string {
	key := base64.StdEncoding.EncodeToString(make([]byte, 48))
	frame := func(i int) string {
		return fmt.Sprintf(`<svg id="loading-x-anim-%d"><g><path d="x"></path><path d="M 0 0 C 0 10 20 30 40 50 60 70 80 90 100 110"></path></g></svg>`, i)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<html><head><meta name="twitter-site-verification" content="%s"></head><body>`, key)
	for i := range 4 {
		b.WriteString(frame(i))
	}
	b.WriteString(`<script>e={,42:"ondemand.s"}; h={,42:"abc123"}</script></body></html>`)
	return b.String()
}

// synthOndemand carries the row index and one key-byte index in the form the
// ondemand chunk uses.
const synthOndemand = `x=(e[1], 16);y=(e[2], 16)`

// countingGen returns a generator whose home loads are counted and answered by
// home, and a clock the test moves.
func countingGen(home func() (string, error)) (*txGen, *int, *time.Time) {
	calls := 0
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	g := newTxGen(func() (string, error) {
		calls++
		return home()
	}, func(string) (string, error) { return synthOndemand, nil })
	g.now = func() time.Time { return clock }
	return g, &calls, &clock
}

// TestTxGenRetriesAfterWait checks that a failed build is not permanent: within
// txRetryAfter the failure is returned without a new home load, and after it the
// build runs again and can succeed.
func TestTxGenRetriesAfterWait(t *testing.T) {
	fail := true
	g, calls, clock := countingGen(func() (string, error) {
		if fail {
			return "", errors.New("http 503")
		}
		return synthHome(), nil
	})
	if _, err := g.TransactionID("GET", "/i/api/graphql/x/SearchTimeline"); err == nil {
		t.Fatal("first call: want the build error")
	}
	*clock = clock.Add(txRetryAfter - time.Second)
	if _, err := g.TransactionID("GET", "/p"); err == nil || *calls != 1 {
		t.Fatalf("inside the wait: err = %v, home loads = %d; want the stored error and 1 load", err, *calls)
	}
	fail = false
	*clock = clock.Add(2 * time.Second)
	id, err := g.TransactionID("GET", "/p")
	if err != nil || id == "" || *calls != 2 {
		t.Fatalf("after the wait: id = %q, err = %v, home loads = %d; want an id and 2 loads", id, err, *calls)
	}
}

// TestTxGenBuildsOnce checks a built key is reused: later ids need no home load.
func TestTxGenBuildsOnce(t *testing.T) {
	g, calls, _ := countingGen(func() (string, error) { return synthHome(), nil })
	for i := range 3 {
		if _, err := g.TransactionID("GET", "/p"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if *calls != 1 {
		t.Errorf("home loads = %d, want 1", *calls)
	}
}

// TestTxGenNoAccountStartsNoWait checks that a build that failed before any
// request (no account yet) is retried on the next call, so an account added
// right after startup is used at once.
func TestTxGenNoAccountStartsNoWait(t *testing.T) {
	haveAccount := false
	g, calls, _ := countingGen(func() (string, error) {
		if !haveAccount {
			return "", errNoHomeAccount
		}
		return synthHome(), nil
	})
	if _, err := g.TransactionID("GET", "/p"); !errors.Is(err, errNoHomeAccount) {
		t.Fatalf("first call: err = %v, want errNoHomeAccount", err)
	}
	haveAccount = true
	if _, err := g.TransactionID("GET", "/p"); err != nil || *calls != 2 {
		t.Fatalf("second call: err = %v, home loads = %d; want success and 2 loads", err, *calls)
	}
}
