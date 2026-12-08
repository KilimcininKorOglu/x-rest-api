package xapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// The fixtures copy the TweetDetail shape measured live: the focal tweet as a
// top-level "tweet-" entry, replies in "conversationthread-" module entries, and
// a ShowMore continuation answered by TimelineAddToModule. x.com marks the root
// author's chain "SelfThread" when the root is the focal tweet. alice (100) owns
// the thread, bob (200) comments.

func threadItem(id, author, conv, disp string) string {
	return fmt.Sprintf(`{"itemType":"TimelineTweet","tweetDisplayType":%q,"tweet_results":{"result":{"__typename":"Tweet","rest_id":%q,
	  "core":{"user_results":{"result":{"rest_id":%q}}},
	  "legacy":{"id_str":%q,"full_text":"t","conversation_id_str":%q,"user_id_str":%q}}}}`, disp, id, author, id, conv, author)
}

func moduleTweet(id, author, conv, disp string) string {
	return fmt.Sprintf(`{"entryId":"conversationthread-1-tweet-%s","item":{"itemContent":%s}}`, id, threadItem(id, author, conv, disp))
}

func showMoreItem(value string) string {
	return fmt.Sprintf(`{"entryId":"conversationthread-1-cursor-showmore-9","item":{"itemContent":{"itemType":"TimelineTimelineCursor","value":%q,"cursorType":"ShowMore"}}}`, value)
}

func focalEntry(id, author, conv, disp string) string {
	return fmt.Sprintf(`{"entryId":"tweet-%s","content":{"entryType":"TimelineTimelineItem","itemContent":%s}}`, id, threadItem(id, author, conv, disp))
}

func moduleEntry(items ...string) string {
	return `{"entryId":"conversationthread-1","content":{"entryType":"TimelineTimelineModule","items":[` + strings.Join(items, ",") + `]}}`
}

func detailPage(entries ...string) string {
	return `{"data":{"threaded_conversation_with_injections_v2":{"instructions":[{"type":"TimelineAddEntries","entries":[` +
		strings.Join(entries, ",") + `]}]}}}`
}

func continuationPage(items ...string) string {
	return `{"data":{"threaded_conversation_with_injections_v2":{"instructions":[{"type":"TimelineAddToModule",
	  "moduleEntryId":"conversationthread-1","moduleItems":[` + strings.Join(items, ",") + `]}]}}}`
}

// rootPage is alice's thread 10 seen with 10 as the focal tweet. Each module
// holds a row only one guard excludes: bob's ShowMore cursor comes first and
// must not be taken (its module has no SelfThread item); 21 is alice's reply to
// bob (no mark); 22 is bob's tweet wrongly marked; 30 is alice's marked tweet of
// another conversation.
var rootPage = detailPage(
	focalEntry("10", "100", "10", "SelfThread"),
	moduleEntry(moduleTweet("20", "200", "10", "Tweet"), moduleTweet("21", "100", "10", "Tweet"), showMoreItem("bob-replies")),
	moduleEntry(moduleTweet("11", "100", "10", "SelfThread"), moduleTweet("12", "100", "10", "SelfThread"), showMoreItem("c1")),
	moduleEntry(moduleTweet("22", "200", "10", "SelfThread")),
	moduleEntry(moduleTweet("30", "100", "99", "SelfThread")),
)

// threadPages serves rootPage, its two continuations, and the pages of tweets
// 12 (alice's chain) and 20 (bob's comment) as focal tweets, where x.com marks
// the root "Tweet".
var threadPages = map[string]string{
	"10|":   rootPage,
	"10|c1": continuationPage(moduleTweet("13", "100", "10", "SelfThread"), showMoreItem("c2")),
	"10|c2": continuationPage(moduleTweet("14", "100", "10", "SelfThread")),
	"12|":   detailPage(focalEntry("12", "100", "10", "SelfThread"), moduleEntry(moduleTweet("10", "100", "10", "Tweet"))),
	"20|":   detailPage(focalEntry("20", "200", "10", "Tweet"), moduleEntry(moduleTweet("10", "100", "10", "Tweet"))),
}

// pageFetcher serves pages by "focal|cursor" and records every call. A page it
// lacks is an upstream error.
type pageFetcher struct {
	pages map[string]string
	calls []string
}

func (p *pageFetcher) fetch(t *testing.T) detailFetch {
	return func(focal, cursor string) (map[string]any, error) {
		key := focal + "|" + cursor
		p.calls = append(p.calls, key)
		raw, ok := p.pages[key]
		if !ok {
			return nil, errors.New("no page " + key)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("fixture %s: %v", key, err)
		}
		return m, nil
	}
}

func tweetIDs(ts []Tweet) []string {
	ids := []string{}
	for _, t := range ts {
		ids = append(ids, t.RestID)
	}
	return ids
}

// TestTweetThread checks the thread is the root plus alice's marked chain,
// followed through the chain module's ShowMore cursor, from any tweet of the
// conversation.
func TestTweetThread(t *testing.T) {
	want := []string{"10", "11", "12", "13", "14"}
	cases := []struct {
		name, input string
		calls       []string
	}{
		{"root", "10", []string{"10|", "10|c1", "10|c2"}},
		{"chain reply", "12", []string{"12|", "10|", "10|c1", "10|c2"}},
		{"commenter reply", "20", []string{"20|", "10|", "10|c1", "10|c2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &pageFetcher{pages: threadPages}
			got, err := collectSelfThread(c.input, p.fetch(t))
			if err != nil {
				t.Fatalf("collectSelfThread: %v", err)
			}
			checkFields(t, []fieldCheck{
				{"ids", strings.Join(tweetIDs(got), ","), strings.Join(want, ",")},
				{"calls", strings.Join(p.calls, " "), strings.Join(c.calls, " ")},
			})
		})
	}
}

// TestTweetThreadEdges covers a root without a chain (only the root), a page
// without the asked tweet (no tweets, even when a marked tweet without an author
// is on it), a conversation_id that is not a numeric
// id (never sent back to x.com as a focal id), and a cursor x.com repeats.
func TestTweetThreadEdges(t *testing.T) {
	cases := []struct {
		name, input string
		pages       map[string]string
		ids, calls  string
	}{
		{"root without chain", "50", map[string]string{
			"50|": detailPage(focalEntry("50", "100", "50", "Tweet"), moduleEntry(moduleTweet("51", "200", "50", "Tweet"))),
		}, "50", "50|"},
		{"root missing from its page", "62", map[string]string{
			"62|": detailPage(focalEntry("62", "100", "60", "Tweet")),
			"60|": detailPage(moduleEntry(moduleTweet("61", "", "60", "SelfThread"))),
		}, "", "62| 60|"},
		{"non-numeric conversation id", "40", map[string]string{
			"40|": detailPage(focalEntry("40", "100", "../40", "SelfThread")),
		}, "40", "40|"},
		{"repeated cursor", "70", map[string]string{
			"70|":   detailPage(focalEntry("70", "100", "70", "SelfThread"), moduleEntry(moduleTweet("71", "100", "70", "SelfThread"), showMoreItem("c3"))),
			"70|c3": continuationPage(moduleTweet("72", "100", "70", "SelfThread"), showMoreItem("c3")),
		}, "70,71,72", "70| 70|c3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &pageFetcher{pages: c.pages}
			got, err := collectSelfThread(c.input, p.fetch(t))
			if err != nil {
				t.Fatalf("collectSelfThread: %v", err)
			}
			checkFields(t, []fieldCheck{{"ids", strings.Join(tweetIDs(got), ","), c.ids}, {"calls", strings.Join(p.calls, " "), c.calls}})
		})
	}
}

// TestTweetThreadErrors checks a failed root read and a failed continuation are
// returned, not replaced by the tweets read so far.
func TestTweetThreadErrors(t *testing.T) {
	cases := []struct {
		name, input string
		pages       map[string]string
	}{
		{"root read fails", "12", map[string]string{"12|": threadPages["12|"]}},
		{"continuation read fails", "10", map[string]string{"10|": rootPage}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := collectSelfThread(c.input, (&pageFetcher{pages: c.pages}).fetch(t))
			if err == nil || got != nil {
				t.Fatalf("collectSelfThread = %v, %v; want nil and an error", got, err)
			}
		})
	}
}

// TestTweetThreadPageCap checks a chain whose ShowMore cursor never ends stops
// after selfThreadPages continuations.
func TestTweetThreadPageCap(t *testing.T) {
	calls := 0
	fetch := func(focal, cursor string) (map[string]any, error) {
		calls++
		raw := continuationPage(moduleTweet(fmt.Sprint(100+calls), "100", "80", "SelfThread"), showMoreItem(fmt.Sprint("c", calls)))
		if cursor == "" {
			raw = detailPage(focalEntry("80", "100", "80", "SelfThread"), moduleEntry(showMoreItem("c0"), moduleTweet("81", "100", "80", "SelfThread")))
		}
		var m map[string]any
		err := json.Unmarshal([]byte(raw), &m)
		return m, err
	}
	if _, err := collectSelfThread("80", fetch); err != nil {
		t.Fatalf("collectSelfThread: %v", err)
	}
	if calls != 1+selfThreadPages {
		t.Errorf("fetches = %d; want %d", calls, 1+selfThreadPages)
	}
}

// rankingRecorder answers TweetDetail requests from threadPages, keyed by the
// focalTweetId and cursor variables, and records each rankingMode it was sent.
type rankingRecorder struct {
	bodyClient
	t        *testing.T
	rankings []string
}

func (r *rankingRecorder) Do(req *http.Request) (*http.Response, error) {
	var vars map[string]any
	if err := json.Unmarshal([]byte(req.URL.Query().Get("variables")), &vars); err != nil {
		r.t.Fatalf("variables of %s: %v", req.URL, err)
	}
	r.rankings = append(r.rankings, asString(vars["rankingMode"]))
	r.body = threadPages[asString(vars["focalTweetId"])+"|"+asString(vars["cursor"])]
	return r.bodyClient.Do(req)
}

// TestTweetThreadRanking checks every TweetDetail read of a thread asks for the
// Relevance ranking, the only one in which x.com marks the chain (measured:
// Recency and Likes mark the root alone and send no ShowMore cursor).
func TestTweetThreadRanking(t *testing.T) {
	rec := &rankingRecorder{t: t}
	c := NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	got, err := c.TweetThread("12")
	if err != nil {
		t.Fatalf("TweetThread: %v", err)
	}
	checkFields(t, []fieldCheck{
		{"ids", strings.Join(tweetIDs(got), ","), "10,11,12,13,14"},
		{"rankings", strings.Join(rec.rankings, ","), "Relevance,Relevance,Relevance,Relevance"},
	})
}

// TestDetailVars checks the TweetDetail variable names the web client sends:
// focalTweetId, rankingMode and the module cursor.
func TestDetailVars(t *testing.T) {
	got := detailVars("10", "Recency", "c1")
	want := map[string]any{"focalTweetId": "10", "rankingMode": "Recency", "cursor": "c1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("detailVars = %v; want %v", got, want)
	}
	if got := detailVars("10", "", ""); !reflect.DeepEqual(got, map[string]any{"focalTweetId": "10"}) {
		t.Errorf("detailVars without mode and cursor = %v", got)
	}
}
