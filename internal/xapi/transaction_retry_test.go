package xapi

import (
	"bytes"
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
func synthHome() string { return synthHomeKey(0) }

// synthHomeKey is synthHome whose 48 verification bytes all hold fill. A fill
// that is a multiple of 16 still selects frame 0 and row 0.
func synthHomeKey(fill byte) string {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 48))
	frame := func(i int) string {
		return fmt.Sprintf(`<svg id="loading-x-anim-%d"><g><path d="x"></path><path d="M 0 0 C 0 10 20 30 40 50 60 70 80 90 100 110"></path></g></svg>`, i)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<html><head><meta name="twitter-site-verification" content="%s"></head><body>`, key)
	for i := range 4 {
		b.WriteString(frame(i))
	}
	b.WriteString(`<script>`)
	b.WriteString(chunkBuilder(`7:"bundle.Lists",42:"ondemand.s"`, `7:"0123456789abcdef",42:"abc123"`))
	b.WriteString(`</script></body></html>`)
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
	if _, _, err := g.TransactionID("GET", "/i/api/graphql/x/SearchTimeline"); err == nil {
		t.Fatal("first call: want the build error")
	}
	*clock = clock.Add(txRetryAfter - time.Second)
	if _, _, err := g.TransactionID("GET", "/p"); err == nil || *calls != 1 {
		t.Fatalf("inside the wait: err = %v, home loads = %d; want the stored error and 1 load", err, *calls)
	}
	fail = false
	*clock = clock.Add(2 * time.Second)
	id, _, err := g.TransactionID("GET", "/p")
	if err != nil || id == "" || *calls != 2 {
		t.Fatalf("after the wait: id = %q, err = %v, home loads = %d; want an id and 2 loads", id, err, *calls)
	}
}

// TestTxGenBuildsOnce checks a built key is reused: later ids need no home load.
func TestTxGenBuildsOnce(t *testing.T) {
	g, calls, _ := countingGen(func() (string, error) { return synthHome(), nil })
	for i := range 3 {
		if _, _, err := g.TransactionID("GET", "/p"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if *calls != 1 {
		t.Errorf("home loads = %d, want 1", *calls)
	}
}

// chunkBuilder is the chunk URL builder in the shape the logged-in home page
// carries it, with the given name and hash table entries.
func chunkBuilder(names, hashes string) string {
	return `t.u=e=>(({` + names + `})[e]||e)+"."+({` + hashes + `})[e]+"a.js"`
}

// TestFetchOndemandHash checks the ondemand.s URL is built from the hash the
// chunk map gives that chunk, including a non-hex hash.
func TestFetchOndemandHash(t *testing.T) {
	var asked []string
	g := newTxGen(nil, func(url string) (string, error) {
		asked = append(asked, url)
		return synthOndemand, nil
	})
	page := chunkBuilder(`7:"bundle.Lists",42:"ondemand.s"`, `7:"0123456789abcdef",42:"a1B2_c-3"`)
	if _, err := g.fetchOndemand(page); err != nil {
		t.Fatalf("fetchOndemand: %v", err)
	}
	want := "https://abs.twimg.com/responsive-web/client-web/ondemand.s.a1B2_c-3a.js"
	if len(asked) != 1 || asked[0] != want {
		t.Errorf("asset requests = %q, want [%s]", asked, want)
	}
}

// TestFetchOndemandRefusesAmbiguousMaps checks that a chunk map which could
// point at the wrong file is refused before any chunk is requested.
func TestFetchOndemandRefusesAmbiguousMaps(t *testing.T) {
	pages := map[string]string{
		"no builder":           `e={,42:"ondemand.s"}; h={,42:"abc123"}`,
		"chunk listed twice":   chunkBuilder(`42:"ondemand.s"`, `42:"abc123",42:"def456"`),
		"hash not URL-safe":    chunkBuilder(`42:"ondemand.s"`, `42:"ab/../c"`),
		"no ondemand.s chunk":  chunkBuilder(`7:"bundle.Lists"`, `7:"abc123",42:"def456"`),
		"two ondemand.s names": chunkBuilder(`41:"ondemand.s",42:"ondemand.s"`, `41:"abc123",42:"def456"`),
		"ondemand.s no hash":   chunkBuilder(`42:"ondemand.s"`, `7:"abc123"`),
	}
	for name, page := range pages {
		var asked []string
		g := newTxGen(nil, func(url string) (string, error) {
			asked = append(asked, url)
			return synthOndemand, nil
		})
		if _, err := g.fetchOndemand(page); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if len(asked) != 0 {
			t.Errorf("%s: asset requests = %q, want none", name, asked)
		}
	}
}

// TestTxGenBuildsWithoutAccount checks the key is built with no account at all:
// the web client page comes from x.com/i/jf/, which x.com serves to a request
// with no cookie, so the transaction-id no longer waits for an account.
func TestTxGenBuildsWithoutAccount(t *testing.T) {
	s, seen := pageSession(respondByURL(map[string]struct {
		status int
		body   string
	}{"https://x.com/i/jf/": {200, synthHome() + loggedInHome}}))
	g := newTxGen(func() (string, error) { return s.fetchHome(t.Context()) }, func(string) (string, error) { return synthOndemand, nil })
	if id, _, err := g.TransactionID("GET", "/p"); err != nil || id == "" {
		t.Fatalf("TransactionID = %q, %v; want an id", id, err)
	}
	if len(*seen) != 1 || (*seen)[0].URL.String() != "https://x.com/i/jf/" {
		t.Errorf("page requests = %d; want one GET of https://x.com/i/jf/", len(*seen))
	}
}
