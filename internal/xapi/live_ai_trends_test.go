//go:build live

package xapi

import "testing"

// TestLiveAITrend reads an AI news story that Explore shows today: its typed
// summary, its Top and Latest timeline ids, and the tweets of the Top timeline.
// It then checks an id x.com has no story for gives nil and no error.
func TestLiveAITrend(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	id := liveAITrendID(t, c)
	tr, err := c.AITrend(id)
	if err != nil || tr == nil {
		t.Fatalf("AITrend(%s) = %+v, %v; want the story", id, tr, err)
	}
	set := map[string]bool{"id": tr.ID == id, "title": tr.Title != "", "summary": tr.Summary != "",
		"top timeline": tr.TopTimelineID != "", "latest timeline": tr.LatestTimelineID != "",
		"last update": tr.LastUpdatedAt != ""}
	for field, ok := range set {
		if !ok {
			t.Errorf("AITrend(%s): %s missing in %+v", id, field, tr)
		}
	}
	tweets, _, err := c.TimelineTweets(tr.TopTimelineID, 20, "")
	if err != nil || len(tweets) == 0 {
		t.Errorf("TimelineTweets(top of %s) = %d tweets, %v; want tweets", id, len(tweets), err)
	}
	t.Logf("%s: %d topics, %d top tweets", id, len(tr.Topics), len(tweets))
	if none, err := c.AITrend("0"); err != nil || none != nil {
		t.Errorf("AITrend(0) = %+v, %v; want nil, nil", none, err)
	}
}

// liveAITrendID returns the trend_id of the first AI story Explore lists, and
// skips the test when Explore lists none today.
func liveAITrendID(t *testing.T, c *XClient) string {
	t.Helper()
	trends, err := c.ExploreTrends()
	if err != nil {
		t.Fatalf("ExploreTrends: %v", err)
	}
	for _, tr := range trends {
		if tr.TrendID != "" {
			return tr.TrendID
		}
	}
	t.Skip("Explore lists no AI story today")
	return ""
}

// TestLiveStoryTopic reads the "Top Stories" topic and checks every story has
// a trend_id and a name, and that the limit caps the list.
func TestLiveStoryTopic(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	stories, err := c.StoryTopic("Top Stories", 5)
	if err != nil || len(stories) == 0 || len(stories) > 5 {
		t.Fatalf("StoryTopic(Top Stories, 5) = %d stories, %v; want 1 to 5", len(stories), err)
	}
	for _, st := range stories {
		if st.TrendID == "" || st.Name == "" {
			t.Errorf("story without trend_id or name: %+v", st)
		}
	}
	none, err := c.StoryTopic("Entertainment", 5)
	if err != nil || len(none) != 0 {
		t.Errorf("StoryTopic(Entertainment) = %d stories, %v; want 0 and no error", len(none), err)
	}
}
