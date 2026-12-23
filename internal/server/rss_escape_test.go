package server

import (
	"encoding/xml"
	"net/http/httptest"
	"testing"

	"x-rest-api/internal/xapi"
)

// readFeedItem answers one tweet as RSS and returns the item as a feed reader
// sees it, after the XML is decoded.
func readFeedItem(t *testing.T, tweet xapi.Tweet) (title, description string) {
	t.Helper()
	w := httptest.NewRecorder()
	r := withMedia(httptest.NewRequest("GET", "/v1/users/alice/tweets", nil), mediaRSS)
	writeResult(w, r, []xapi.Tweet{tweet}, "")
	var feed struct {
		Items []struct {
			Title       string `xml:"title"`
			Description string `xml:"description"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatalf("feed is not well-formed XML: %v\n%s", err, w.Body.String())
	}
	if len(feed.Items) != 1 {
		t.Fatalf("feed has %d items, want 1\n%s", len(feed.Items), w.Body.String())
	}
	return feed.Items[0].Title, feed.Items[0].Description
}

// TestRSSTitleIsPlainText checks the title carries what the author typed: the
// RSS profile reads every element but the description as plain text, so a
// reader shows an entity left in it as is.
func TestRSSTitleIsPlainText(t *testing.T) {
	for _, text := range []string{"Q&amp;A: 1 &lt; 2", "Q&A: 1 < 2"} {
		title, _ := readFeedItem(t, xapi.Tweet{UserScreenName: "alice", Text: text})
		if title != "@alice: Q&A: 1 < 2" {
			t.Errorf("text %q: title %q, want %q", text, title, "@alice: Q&A: 1 < 2")
		}
	}
}

// TestRSSDescriptionShowsTweetTextAsText checks a reader that renders the
// description as HTML, as RSS 2.0 allows, shows what the author typed and runs
// none of it. x.com sends a short tweet with &amp; &lt; &gt; and a long one
// raw, so both forms must come out encoded exactly once.
func TestRSSDescriptionShowsTweetTextAsText(t *testing.T) {
	cases := []struct {
		name  string
		tweet xapi.Tweet
		want  string
	}{
		{"short tweet, encoded by x.com",
			xapi.Tweet{Text: "Q&amp;A: 1 &lt; 2 &gt; 0"},
			"<p>Q&amp;A: 1 &lt; 2 &gt; 0</p>"},
		{"long tweet, raw",
			xapi.Tweet{Text: "a & b\n<script>alert(1)</script>"},
			"<p>a &amp; b<br>\n&lt;script&gt;alert(1)&lt;/script&gt;</p>"},
		{"encoded entity typed by the author",
			xapi.Tweet{Text: "write &amp;lt; for a less-than sign"},
			"<p>write &amp;lt; for a less-than sign</p>"},
		{"raw URL parameter that looks like an entity",
			xapi.Tweet{Text: "example.com/?a=1&copy=2"},
			"<p>example.com/?a=1&amp;copy=2</p>"},
		{"community note",
			xapi.Tweet{CommunityNote: "<img src=x onerror=alert(1)> R&D"},
			"<p><b>Community note:</b> &lt;img src=x onerror=alert(1)&gt; R&amp;D</p>"},
		{"address",
			xapi.Tweet{URL: `https://x.com/a"><b>/status/1`},
			`<p><a href="https://x.com/a&#34;&gt;&lt;b&gt;/status/1">https://x.com/a&#34;&gt;&lt;b&gt;/status/1</a></p>`},
	}
	for _, c := range cases {
		if _, got := readFeedItem(t, c.tweet); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
