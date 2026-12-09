package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

const (
	// defaultStoryTopic is the topic the x.com "Today's News" sidebar reads
	// when its feature switch names none.
	defaultStoryTopic = "Top Stories"
	// maxStoryCount is the most stories x.com returns for one topic: a larger
	// limit still gets 250.
	maxStoryCount = 250
)

// aiTrend serves GET /v1/trends/ai/{trendId}: the AI-written summary of one
// "Today's News" story. An id x.com has no story for is a 404; the raw media type keeps
// x.com's 200 reply.
func (s *Server) aiTrend(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "trendId")
	s.serveRead(w, r, false, "AiTrendByRestId", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "AiTrendByRestId", map[string]any{"trendId": id}, "", 0)
		}
		t, err := c.AITrend(id)
		if err == nil && t == nil {
			return nil, "", errNotFound
		}
		return t, "", err
	})
}

// aiTrendPosts serves GET /v1/trends/ai/{trendId}/posts (label xapi.AITrendTop) and
// /posts/latest (xapi.AITrendLatest): the tweets of the story's timeline with
// that label. The story is read first, because x.com names the timeline there;
// an unknown story is a 404 before any timeline read.
func (s *Server) aiTrendPosts(label string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, count, cursor := chi.URLParam(r, "trendId"), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, "GenericTimelineById", func(c *xapi.XClient) (any, string, error) {
			tid, err := c.AITrendTimelineID(id, label)
			if err != nil {
				return nil, "", err
			}
			if wantsRaw(r) {
				return rawByVars(c, "GenericTimelineById", map[string]any{"timelineId": tid}, cursor, count)
			}
			return asRead(c.TimelineTweets(tid, count, cursor))
		})
	}
}

// aiStories serves GET /v1/trends/stories (the Top Stories topic) and
// /v1/trends/stories/{topic}: the stories of one "Today's News" topic. X-Count
// (1 to 250, storiesCount) is checked by the route's negotiation before any
// account is picked.
func (s *Server) aiStories(w http.ResponseWriter, r *http.Request) {
	limit := countParam(r)
	topic, err := pathText(r, "topic")
	if err != nil {
		fail(w, r, err)
		return
	}
	if topic == "" {
		topic = defaultStoryTopic
	}
	s.serveRead(w, r, false, "useStoryTopicQuery", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "useStoryTopicQuery", map[string]any{"rest_id": topic, "limit": limit}, "", 0)
		}
		st, err := c.StoryTopic(topic, limit)
		return asRead(st, "", err)
	})
}
