package xapi

import "fmt"

// aiTrendTabs maps a posts tab of an AI story to the label x.com gives its
// timeline in the AiTrendByRestId reply (page.post_timelines[].label).
var aiTrendTabs = map[string]string{"top": "Top", "latest": "Latest"}

// AITrendTabLabel returns x.com's label for a posts tab: "" and "top" are Top,
// "latest" is Latest. ok is false for any other tab.
func AITrendTabLabel(tab string) (label string, ok bool) {
	if tab == "" {
		tab = "top"
	}
	label, ok = aiTrendTabs[tab]
	return label, ok
}

// AITrend returns the AI "Today's News" story with id, or nil when x.com has
// none. For an unknown id x.com answers 200 with a result that holds no title
// and no text: most ids get only rest_id back, some an empty placeholder page.
func (c *XClient) AITrend(id string) (*AITrend, error) {
	payload, err := c.call("AiTrendByRestId", map[string]any{"trendId": id})
	if err != nil {
		return nil, err
	}
	res := asMap(dig(payload, "data", "ai_trend_by_rest_id", "result"))
	if res == nil {
		return nil, fmt.Errorf("AITrend: %s", responseErr(payload))
	}
	return parseAITrend(res), nil
}

// parseAITrend maps an AiTrendByRestId result, or returns nil when it carries
// neither a title nor a summary.
func parseAITrend(res map[string]any) *AITrend {
	page := asMap(res["page"])
	t := &AITrend{
		ID:         asString(res["rest_id"]),
		Title:      asString(dig(page, "article", "title")),
		Summary:    asString(dig(page, "article", "article_text", "text")),
		Disclaimer: asString(page["disclaimer"]),
	}
	if t.Title == "" && t.Summary == "" {
		return nil
	}
	for _, v := range asSlice(dig(res, "contexts", "topics")) {
		if s := asString(v); s != "" {
			t.Topics = append(t.Topics, s)
		}
	}
	if ms, ok := page["last_updated_at_ms"]; ok {
		t.LastUpdatedAt = epochToISO(ms)
	}
	t.TopTimelineID = postTimelineID(page, "Top")
	t.LatestTimelineID = postTimelineID(page, "Latest")
	return t
}

// postTimelineID returns the id of the post timeline x.com labels label.
func postTimelineID(page map[string]any, label string) string {
	for _, v := range asSlice(page["post_timelines"]) {
		m := asMap(v)
		if asString(m["label"]) == label {
			return asString(dig(m, "post_timeline", "id"))
		}
	}
	return ""
}

// AITrendTimelineID returns the id of the post timeline x.com labels label for
// the AI story id. ErrNotFound means x.com has no story with id.
func (c *XClient) AITrendTimelineID(id, label string) (string, error) {
	t, err := c.AITrend(id)
	if err != nil {
		return "", err
	}
	if t == nil {
		return "", ErrNotFound
	}
	tid := t.TopTimelineID
	if label == "Latest" {
		tid = t.LatestTimelineID
	}
	if tid == "" {
		return "", fmt.Errorf("AITrend %s: no %s post timeline in the reply", id, label)
	}
	return tid, nil
}

// TimelineTweets returns the tweets of a generic timeline (GenericTimelineById),
// such as the post timeline of an AI story.
func (c *XClient) TimelineTweets(timelineID string, count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "GenericTimelineById", map[string]any{"timelineId": timelineID},
		parseTimelineTweets, tweetKey, count, cursor)
}

// StoryTopic returns up to limit stories of a "Today's News" topic
// (useStoryTopicQuery). The topic name is case-sensitive; x.com answers a name
// it does not know with an empty list.
func (c *XClient) StoryTopic(topic string, limit int) ([]AIStory, error) {
	payload, err := c.call("useStoryTopicQuery", map[string]any{"rest_id": topic, "limit": limit})
	if err != nil {
		return nil, err
	}
	if asMap(dig(payload, "data", "story_topic")) == nil {
		return nil, fmt.Errorf("StoryTopic: %s", responseErr(payload))
	}
	return parseStories(payload), nil
}

// parseStories maps the story_topic items; an item without a story id or
// core fields is skipped, as the x.com client skips it.
func parseStories(payload map[string]any) []AIStory {
	out := []AIStory{}
	for _, v := range asSlice(dig(payload, "data", "story_topic", "stories", "items")) {
		res := asMap(dig(asMap(v), "trend_results", "result"))
		core := asMap(res["core"])
		id := asString(res["rest_id"])
		if id == "" || core == nil {
			continue
		}
		out = append(out, AIStory{
			TrendID:   id,
			Name:      asString(core["name"]),
			Hook:      asString(core["hook"]),
			Category:  asString(core["category"]),
			CreatedAt: epochToISO(core["created_at_ms"]),
			PostCount: asInt64(res["post_count"]),
		})
	}
	return out
}
