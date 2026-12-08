package xapi

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
)

// homeWithChunkMap has the chunk URL builder in the shape the logged-in x.com
// home page carries it: a name table for some chunks, a hash table for all.
const homeWithChunkMap = `<script>t.e=e=>Promise.all([]),t.u=e=>(({12:"bundle.Lists",34:"i18n/ar"})[e]||e)+"."+({12:"0123456789abcdef",34:"fedcba9876543210",56:"00112233aabbccdd"})[e]+"a.js",t.miniCssF=e=>{}</script>`

// TestChunkURLs checks that every chunk in the hash table gets a URL, a named
// chunk under its name and an unnamed one under its numeric id, in the form the
// web client loads from abs.twimg.com.
func TestChunkURLs(t *testing.T) {
	cm, err := parseChunkMap(homeWithChunkMap)
	if err != nil {
		t.Fatalf("parseChunkMap: %v", err)
	}
	want := []string{
		"https://abs.twimg.com/responsive-web/client-web/bundle.Lists.0123456789abcdefa.js",
		"https://abs.twimg.com/responsive-web/client-web/i18n/ar.fedcba9876543210a.js",
		"https://abs.twimg.com/responsive-web/client-web/56.00112233aabbccdda.js",
	}
	if got := cm.urls(); !slices.Equal(got, want) {
		t.Errorf("urls = %v, want %v", got, want)
	}
}

// TestChunkURLsExponentIDs checks the ids the minifier writes in exponent form,
// as the live page does for chunks 1000 and 9000. The web client looks a chunk
// up by its number, so 1e3 is chunk 1000 and its unnamed URL starts with 1000;
// neither id may be read as chunk 3.
func TestChunkURLsExponentIDs(t *testing.T) {
	home := `t.u=e=>(({9e3:"loader.SignupModule"})[e]||e)+"."+({1e3:"0123456789abcdef",9e3:"fedcba9876543210",12e3:"00112233aabbccdd"})[e]+"a.js"`
	cm, err := parseChunkMap(home)
	if err != nil {
		t.Fatalf("parseChunkMap: %v", err)
	}
	want := []string{
		"https://abs.twimg.com/responsive-web/client-web/1000.0123456789abcdefa.js",
		"https://abs.twimg.com/responsive-web/client-web/loader.SignupModule.fedcba9876543210a.js",
		"https://abs.twimg.com/responsive-web/client-web/12000.00112233aabbccdda.js",
	}
	if got := cm.urls(); !slices.Equal(got, want) {
		t.Errorf("urls = %v, want %v", got, want)
	}
}

// TestChunkURLsMissing checks that a page without the builder, such as the
// logged-out page, with an empty hash table, or with an id whose exponent no
// real chunk has, is an error, not an empty or invented set.
func TestChunkURLsMissing(t *testing.T) {
	pages := map[string]string{
		"no builder":    `<html><script src="https://abs.twimg.com/responsive-web/client-web/main.1a.js"></script></html>`,
		"empty table":   `t.u=e=>(({})[e]||e)+"."+({})[e]+"a.js"`,
		"huge exponent": `t.u=e=>(({})[e]||e)+"."+({1e99:"0123456789abcdef"})[e]+"a.js"`,
		// In JavaScript 1e3 and 1000 are the same object key.
		"same id twice": `t.u=e=>(({})[e]||e)+"."+({1e3:"0123456789abcdef",1000:"fedcba9876543210"})[e]+"a.js"`,
	}
	for name, page := range pages {
		if cm, err := parseChunkMap(page); err == nil {
			t.Errorf("%s: parseChunkMap = %v, want an error", name, cm.urls())
		}
	}
}

// TestScanRelayIDs checks the Relay request objects in the three metadata
// shapes the chunks use, a brace inside a metadata string, and that a request
// whose metadata never closes is skipped.
func TestScanRelayIDs(t *testing.T) {
	js := `a={params:{id:"id1",metadata:{},name:"EmptyMetaQuery",operationKind:"query",text:null}};` +
		`b={params:{id:"id2",metadata:m,name:"VarMetaQuery",operationKind:"query",text:null}};` +
		`c={params:{id:"id3",metadata:{features:["x","y"],extra:{deep:1}},name:"NestedMetaQuery",operationKind:"mutation"}};` +
		`d={params:{id:"id4",metadata:{note:"a}b"},name:"BraceInStringQuery",operationKind:"query"}};` +
		`e={params:{id:"id5",metadata:{never:"closed",name:"BrokenQuery"`
	want := map[string]string{
		"EmptyMetaQuery":     "id1",
		"VarMetaQuery":       "id2",
		"NestedMetaQuery":    "id3",
		"BraceInStringQuery": "id4",
	}
	if got := scanRelayIDs(js); !maps.Equal(got, want) {
		t.Errorf("scanRelayIDs = %v, want %v", got, want)
	}
}

// TestScanChunkReadsBothForms checks that one chunk yields the GraphQL op
// objects and the Relay requests together, with their feature lists.
func TestScanChunkReadsBothForms(t *testing.T) {
	js := `x={queryId:"q1",operationName:"ListMembers",operationType:"query",metadata:{featureSwitches:["f1"]}};` +
		`y={params:{id:"r1",metadata:{},name:"CommunityQuery",operationKind:"query"}}`
	s := scanChunk(js)
	if want := map[string]string{"ListMembers": "q1", "CommunityQuery": "r1"}; !maps.Equal(s.ids, want) {
		t.Errorf("ids = %v, want %v", s.ids, want)
	}
	if got := s.feats["ListMembers"]; !slices.Equal(got, []string{"f1"}) {
		t.Errorf("ListMembers flags = %v", got)
	}
}

// TestMergeChunkScans checks the chunk merge: an op every chunk gives the same
// queryId keeps it, an op two chunks give different queryIds is left out, and a
// feature list keeps the first chunk's list.
func TestMergeChunkScans(t *testing.T) {
	scans := []chunkScan{
		{ids: map[string]string{"Bookmarks": "b1", "BroadcastQuery": "c1"}, feats: map[string][]string{"Bookmarks": {"f1"}}},
		{ids: map[string]string{"Bookmarks": "b1", "BroadcastQuery": "c2"}, feats: map[string][]string{"Bookmarks": {"f2"}}},
		{ids: map[string]string{"BroadcastQuery": "c1", "ListMembers": "l1"}},
	}
	ids, feats := mergeChunkScans(scans)
	if want := map[string]string{"Bookmarks": "b1", "ListMembers": "l1"}; !maps.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if got := feats["Bookmarks"]; !slices.Equal(got, []string{"f1"}) {
		t.Errorf("Bookmarks flags = %v, want [f1]", got)
	}
}

// TestCombineManifestMainWins checks that where the main bundle and a chunk
// declare the same op, the main bundle's queryId and flags are kept.
func TestCombineManifestMainWins(t *testing.T) {
	mainIDs := map[string]string{"CreateTweet": "main1"}
	mainFeats := map[string][]string{"CreateTweet": {"mf"}}
	scans := []chunkScan{{
		ids:   map[string]string{"CreateTweet": "chunk1", "Bookmarks": "b1"},
		feats: map[string][]string{"CreateTweet": {"cf"}, "Bookmarks": {"bf"}},
	}}
	ids, feats := combineManifest(mainIDs, mainFeats, scans)
	if want := map[string]string{"CreateTweet": "main1", "Bookmarks": "b1"}; !maps.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if got := feats["CreateTweet"]; !slices.Equal(got, []string{"mf"}) {
		t.Errorf("CreateTweet flags = %v, want [mf]", got)
	}
}

// countingFetch serves chunk JS by URL and counts the downloads per URL. A URL
// listed in failures fails that many times before it succeeds.
type countingFetch struct {
	mu       sync.Mutex
	calls    map[string]int
	failures map[string]int
}

func (f *countingFetch) fetch(url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[url]++
	if f.calls[url] <= f.failures[url] {
		return "", errors.New("connection reset")
	}
	return `x={queryId:"id-` + url + `",operationName:"Op` + url + `"}`, nil
}

// TestScanAllRetriesOnce checks that a chunk that fails once is downloaded a
// second time and its scan is returned.
func TestScanAllRetriesOnce(t *testing.T) {
	f := &countingFetch{failures: map[string]int{"b": 1}}
	var c chunkCache
	scans, err := c.scanAll([]string{"a", "b"}, f.fetch)
	if err != nil {
		t.Fatalf("scanAll: %v", err)
	}
	if f.calls["b"] != 2 || scans[1].ids["Opb"] != "id-b" {
		t.Errorf("b fetched %d times, scan %v; want 2 fetches and its queryId", f.calls["b"], scans[1].ids)
	}
}

// TestScanAllFailsOnAChunk checks that a chunk failing twice fails the whole
// scan with no result and an error naming it, while the chunks that downloaded
// stay cached so the next refresh does not fetch them again.
func TestScanAllFailsOnAChunk(t *testing.T) {
	f := &countingFetch{failures: map[string]int{"b": 2}}
	var c chunkCache
	scans, err := c.scanAll([]string{"a", "b", "c"}, f.fetch)
	if err == nil || scans != nil {
		t.Fatalf("scanAll = %v, %v; want no scans and an error", scans, err)
	}
	if !strings.Contains(err.Error(), "fetch chunk b") || !strings.Contains(err.Error(), "1 chunk(s) failed") {
		t.Errorf("error %q does not name the failed chunk and the count", err)
	}
	if _, ok := c.get("b"); ok {
		t.Error("the failed chunk was cached")
	}
	if _, ok := c.get("a"); !ok {
		t.Error("a downloaded chunk was not cached")
	}
}

// TestScanAllUsesCache checks that a second scan downloads only the URLs the
// first one did not see.
func TestScanAllUsesCache(t *testing.T) {
	f := &countingFetch{}
	var c chunkCache
	if _, err := c.scanAll([]string{"a", "b"}, f.fetch); err != nil {
		t.Fatalf("first scanAll: %v", err)
	}
	scans, err := c.scanAll([]string{"a", "b", "c"}, f.fetch)
	if err != nil {
		t.Fatalf("second scanAll: %v", err)
	}
	if want := map[string]int{"a": 1, "b": 1, "c": 1}; !maps.Equal(f.calls, want) {
		t.Errorf("downloads = %v, want %v", f.calls, want)
	}
	if scans[0].ids["Opa"] != "id-a" || scans[2].ids["Opc"] != "id-c" {
		t.Errorf("scans = %v", scans)
	}
}
