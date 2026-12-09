package xapi

import (
	"encoding/json"
	"reflect"
	"testing"
)

// aiTrendResult is an AiTrendByRestId result in the shape x.com sends for a
// real story, with synthetic values. Latest is listed before Top, so a parser
// that picks the timeline by position instead of by label fails.
const aiTrendResult = `{"rest_id":"12","contexts":{"topics":["Technology","AI"]},"page":{` +
	`"article":{"article_text":{"entities":[],"text":"People compare notes on a new phone."},"title":"New Phone Draws Reviews"},` +
	`"available_actions":[],"disclaimer":"This story is a summary of posts on X.","last_updated_at_ms":1700000000000,` +
	`"post_timelines":[{"label":"Latest","post_timeline":{"id":"TGF0ZXN0"}},{"label":"Top","post_timeline":{"id":"VG9w"}}]}}`

func decodeMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return m
}

// TestParseAITrend checks the story fields come from the reply paths the x.com
// client reads, and each timeline id from the entry with its label.
func TestParseAITrend(t *testing.T) {
	tr := parseAITrend(decodeMap(t, aiTrendResult))
	if tr == nil {
		t.Fatal("parseAITrend returned nil for a story with a title")
	}
	checkFields(t, []fieldCheck{
		{"ID", tr.ID, "12"},
		{"Title", tr.Title, "New Phone Draws Reviews"},
		{"Summary", tr.Summary, "People compare notes on a new phone."},
		{"LastUpdatedAt", tr.LastUpdatedAt, "2023-11-14T22:13:20Z"},
		{"Disclaimer", tr.Disclaimer, "This story is a summary of posts on X."},
		{"TopTimelineID", tr.TopTimelineID, "VG9w"},
		{"LatestTimelineID", tr.LatestTimelineID, "TGF0ZXN0"},
	})
	if want := []string{"Technology", "AI"}; !reflect.DeepEqual(tr.Topics, want) {
		t.Errorf("Topics = %v; want %v", tr.Topics, want)
	}
}

// TestParseAITrendWithoutStory checks the two replies x.com gives an id it has
// no story for (measured on 0, 1, int64 max and a real id plus one) are no
// story: a result with only rest_id, and a placeholder page with an empty title
// and text but topics and timeline ids.
func TestParseAITrendWithoutStory(t *testing.T) {
	cases := map[string]string{
		"rest_id only": `{"rest_id":"7"}`,
		"placeholder": `{"rest_id":"1","contexts":{"topics":["hello"]},"page":{"article":{"article_text":{"entities":[],"text":""},"title":""},` +
			`"disclaimer":"This story is a summary of posts on X.","post_timelines":[{"label":"Top","post_timeline":{"id":"VG9w"}}]}}`,
	}
	for name, raw := range cases {
		if tr := parseAITrend(decodeMap(t, raw)); tr != nil {
			t.Errorf("%s: parseAITrend = %+v; want nil", name, tr)
		}
	}
}

// TestParseAITrendWithoutTopics checks a story x.com sends without contexts
// (seen on real stories) still parses, with no topics.
func TestParseAITrendWithoutTopics(t *testing.T) {
	tr := parseAITrend(decodeMap(t, `{"rest_id":"12","page":{"article":{"title":"Only a Title"}}}`))
	if tr == nil || tr.Title != "Only a Title" || tr.Topics != nil || tr.LastUpdatedAt != "" {
		t.Errorf("parseAITrend = %+v; want the title, no topics and no update time", tr)
	}
}

// TestAITrendTabLabel checks the posts tabs map to the labels x.com gives the
// timelines, top by default, and any other tab is refused.
func TestAITrendTabLabel(t *testing.T) {
	cases := []struct {
		tab, label string
		ok         bool
	}{
		{"", "Top", true},
		{"top", "Top", true},
		{"latest", "Latest", true},
		{"Top", "", false},
		{"media", "", false},
		{"top ", "", false},
	}
	for _, tc := range cases {
		label, ok := AITrendTabLabel(tc.tab)
		if label != tc.label || ok != tc.ok {
			t.Errorf("AITrendTabLabel(%q) = %q, %v; want %q, %v", tc.tab, label, ok, tc.label, tc.ok)
		}
	}
}

// storyTopicBody is a useStoryTopicQuery reply with synthetic values: x.com
// sends created_at_ms as a number and post_count as a string. The last two
// items lack a story id or core fields, which the x.com client skips.
const storyTopicBody = `{"data":{"story_topic":{"id":"U3Rvcnk=","stories":{"items":[` +
	`{"trend_results":{"id":"QQ==","result":{"__typename":"AiTrend","core":{"category":"Sports","created_at_ms":1700000000000,` +
	`"hook":"Fans gather before the final.","name":"Example City Reaches the Final"},"id":"Qg==","post_count":"291","rest_id":"21",` +
	`"social_proof":[{"img_url":"https://pbs.twimg.com/profile_images/1/a_normal.jpg"}]}}},` +
	`{"trend_results":{"id":"Qw==","result":{"__typename":"AiTrend","core":{"name":"No Id"},"post_count":"5"}}},` +
	`{"trend_results":{"id":"RA==","result":{"__typename":"AiTrend","rest_id":"23","post_count":"5"}}}]}}}}`

// TestParseStories checks each story keeps its id, text, category, time and
// post count, and items the x.com client skips are skipped.
func TestParseStories(t *testing.T) {
	st := parseStories(decodeMap(t, storyTopicBody))
	if len(st) != 1 {
		t.Fatalf("parseStories returned %d stories %+v; want 1", len(st), st)
	}
	s := st[0]
	checkFields(t, []fieldCheck{
		{"TrendID", s.TrendID, "21"},
		{"Name", s.Name, "Example City Reaches the Final"},
		{"Hook", s.Hook, "Fans gather before the final."},
		{"Category", s.Category, "Sports"},
		{"CreatedAt", s.CreatedAt, "2023-11-14T22:13:20Z"},
		{"PostCount", s.PostCount, int64(291)},
	})
}

// TestParseStoriesEmpty checks a topic x.com has no stories for gives an empty
// list, not nil, so the reply holds [] instead of null.
func TestParseStoriesEmpty(t *testing.T) {
	st := parseStories(decodeMap(t, `{"data":{"story_topic":{"id":"U3Rvcnk=","stories":{"items":[]}}}}`))
	if st == nil || len(st) != 0 {
		t.Errorf("parseStories = %#v; want an empty, non-nil list", st)
	}
}
