package xapi

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// The files a refresh reads for manifestHome: one main bundle, three lazy
// chunks and the X Calls app's asset.
const (
	manifestHome = loggedInHome + homeWithChunkMap
	mainBundle   = "https://abs.twimg.com/responsive-web/client-web/main.abc123.js"
	listsChunk   = "https://abs.twimg.com/responsive-web/client-web/bundle.Lists.0123456789abcdefa.js"
	arabicChunk  = "https://abs.twimg.com/responsive-web/client-web/i18n/ar.fedcba9876543210a.js"
	numberChunk  = "https://abs.twimg.com/responsive-web/client-web/56.00112233aabbccdda.js"
	callsAsset   = callsBase + "assets/a-1.js"
)

// opJS is one GraphQL operation the way the web client's bundles declare it.
func opJS(op, id, flag string) string {
	return `e.exports={queryId:"` + id + `",operationName:"` + op + `",operationType:"query",metadata:{featureSwitches:["` + flag + `"],fieldToggles:[]}};`
}

// webClient answers the page and asset GETs of a refresh from pages, 404 for any
// other URL, and records them. Chunks download in parallel, so it locks.
type webClient struct {
	mu      sync.Mutex
	pages   map[string]string
	seen    []string
	cookies []string
}

func (w *webClient) do(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	u := r.URL.String()
	w.seen = append(w.seen, u)
	w.cookies = append(w.cookies, requestCookie(r)...)
	body, ok := w.pages[u]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: stubBody{strings.NewReader(body), nil}}, nil
}

// newWebClient returns an x.com whose bundle, chunk and X Calls app each declare
// an op of their own, and also the op of the part that ranks above them with
// another id. The XChat app does not answer.
func newWebClient() *webClient {
	return &webClient{pages: map[string]string{
		jfURL:            manifestHome,
		mainBundle:       opJS("UserByScreenName", "main1", "flag_main"),
		listsChunk:       opJS("ListMembers", "chunk1", "flag_list") + opJS("UserByScreenName", "chunk2", "flag_other"),
		arabicChunk:      "",
		numberChunk:      "",
		callsManifestURL: callsManifest(callsBase, `"assets/a-1.js"`, ``),
		callsAsset:       opJS("scheduledCallsApiList", "app1", "flag_app") + opJS("ListMembers", "app2", "flag_other"),
	}}
}

// TestFetchManifestJoinsEveryPart checks a refresh reads the bundle, every chunk
// and the separate apps, that the bundle's id wins over a chunk's and the web
// client's over an app's, and that an app that cannot be read costs only its own
// ops. No request carries a cookie.
func TestFetchManifestJoinsEveryPart(t *testing.T) {
	w := newWebClient()
	s := &Session{userAgent: "test-agent", do: w.do}

	ids, feats, err := s.FetchManifest(t.Context())

	if err != nil {
		t.Fatalf("FetchManifest: %v", err)
	}
	if want := map[string]string{"UserByScreenName": "main1", "ListMembers": "chunk1", "scheduledCallsApiList": "app1"}; !maps.Equal(ids, want) {
		t.Errorf("queryIds = %v, want %v", ids, want)
	}
	wantFeats := map[string][]string{"UserByScreenName": {"flag_main"}, "ListMembers": {"flag_list"}, "scheduledCallsApiList": {"flag_app"}}
	if !reflect.DeepEqual(feats, wantFeats) {
		t.Errorf("feature flags = %v, want %v", feats, wantFeats)
	}
	if len(w.cookies) != 0 {
		t.Errorf("the refresh sent cookies %q, want none", w.cookies)
	}
}

// TestFetchManifestReadsAChunkOnce checks a second refresh loads the page and
// the bundle again but no chunk it already read: a chunk URL names its content.
func TestFetchManifestReadsAChunkOnce(t *testing.T) {
	w := newWebClient()
	s := &Session{userAgent: "test-agent", do: w.do}
	first, _, err := s.FetchManifest(t.Context())
	if err != nil {
		t.Fatalf("first FetchManifest: %v", err)
	}
	w.seen = nil
	second, _, err := s.FetchManifest(t.Context())
	if err != nil {
		t.Fatalf("second FetchManifest: %v", err)
	}
	if !maps.Equal(first, second) {
		t.Errorf("second refresh = %v, want %v", second, first)
	}
	if want := []string{jfURL, mainBundle, callsManifestURL, chatManifestURL}; !slices.Equal(w.seen, want) {
		t.Errorf("second refresh loaded %v, want %v", w.seen, want)
	}
}

// TestFetchManifestForgetsOldChunks checks the scans of a past x.com release
// leave memory with the refresh that reads the next one, also when that refresh
// fails on a chunk. The chunks it did download stay for the next try.
func TestFetchManifestForgetsOldChunks(t *testing.T) {
	const newLists = "https://abs.twimg.com/responsive-web/client-web/bundle.Lists.9999999999abcdefa.js"
	for name, broken := range map[string]bool{"next release": false, "next release with a broken chunk": true} {
		w := newWebClient()
		s := &Session{userAgent: "test-agent", do: w.do}
		if _, _, err := s.FetchManifest(t.Context()); err != nil {
			t.Fatalf("%s: first FetchManifest: %v", name, err)
		}
		w.pages[jfURL] = strings.Replace(manifestHome, "0123456789abcdef", "9999999999abcdef", 1)
		w.pages[newLists] = w.pages[listsChunk]
		want := []string{newLists, arabicChunk, numberChunk, callsAsset}
		if broken {
			delete(w.pages, newLists)
			want = []string{arabicChunk, numberChunk}
		}
		if _, _, err := s.FetchManifest(t.Context()); (err != nil) != broken {
			t.Fatalf("%s: second FetchManifest: %v, want failure %v", name, err, broken)
		}
		slices.Sort(want)
		if got := slices.Sorted(maps.Keys(s.chunks.scans)); !slices.Equal(got, want) {
			t.Errorf("%s: kept scans %v, want %v", name, got, want)
		}
	}
}

// TestFetchManifestEndsWithItsContext checks a stopping server does not wait for
// a refresh: the end of its context ends the download under way, no further one
// starts, and the refresh gives no ids.
func TestFetchManifestEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := newWebClient()
	s := &Session{userAgent: "test-agent", do: func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if r.URL.String() == mainBundle {
			cancel()
		}
		return w.do(r)
	}}
	ids, _, err := s.FetchManifest(ctx)
	if !errors.Is(err, context.Canceled) || ids != nil {
		t.Errorf("FetchManifest = %v, %v; want no ids and the end of its context", ids, err)
	}
	if want := []string{jfURL, mainBundle}; !slices.Equal(w.seen, want) {
		t.Errorf("the refresh loaded %v, want %v", w.seen, want)
	}
}

// TestFetchManifestIsAllOrNothing checks a web client that can only be read in
// part gives an error and no ids: a caller would save the part as the whole.
func TestFetchManifestIsAllOrNothing(t *testing.T) {
	breaks := map[string]func(pages map[string]string){
		"no page":             func(p map[string]string) { delete(p, jfURL) },
		"page without bundle": func(p map[string]string) { p[jfURL] = webClientMarker + homeWithChunkMap },
		"page without chunks": func(p map[string]string) { p[jfURL] = loggedInHome },
		"bundle missing":      func(p map[string]string) { delete(p, mainBundle) },
		"bundle without ops":  func(p map[string]string) { p[mainBundle] = "var a=1;" },
		"chunk missing":       func(p map[string]string) { delete(p, numberChunk) },
	}
	for name, damage := range breaks {
		w := newWebClient()
		damage(w.pages)
		s := &Session{userAgent: "test-agent", do: w.do}
		if ids, feats, err := s.FetchManifest(t.Context()); err == nil || ids != nil || feats != nil {
			t.Errorf("%s: FetchManifest = %v, %v, %v; want only an error", name, ids, feats, err)
		}
	}
}
