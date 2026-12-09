package server

import (
	"fmt"
	"net/http"
	"strconv"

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

// aiTrend serves GET /v1/trends/ai/{id}: the AI-written summary of one
// "Today's News" story. An id x.com has no story for is a 404; raw=true keeps
// x.com's 200 reply.
func (s *Server) aiTrend(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "AiTrendByRestId", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "AiTrendByRestId", map[string]any{"trendId": id}, "", 0)
		}
		t, err := c.AITrend(id)
		if err == nil && t == nil {
			return nil, "", errNotFound
		}
		return t, "", err
	})
}

// aiTrendPosts serves GET /v1/trends/ai/{id}/posts: the tweets of the story's
// Top (default) or Latest timeline. The story is read first, because x.com
// names the timeline there; an unknown story is a 404 before any timeline read.
func (s *Server) aiTrendPosts(w http.ResponseWriter, r *http.Request) {
	label, ok := xapi.AITrendTabLabel(r.URL.Query().Get("tab"))
	if !ok {
		writeError(w, http.StatusBadRequest, "tab must be top or latest")
		return
	}
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "GenericTimelineById", func(c *xapi.XClient) (any, string, error) {
		tid, err := c.AITrendTimelineID(id, label)
		if err != nil {
			return nil, "", err
		}
		if rawParam(r) {
			return rawByVars(c, "GenericTimelineById", map[string]any{"timelineId": tid}, cursor, count)
		}
		return asRead(c.TimelineTweets(tid, count, cursor))
	})
}

// aiStories serves GET /v1/trends/stories: the stories of one "Today's News"
// topic. count must be 1 to 250; anything else is refused before any account
// is picked.
func (s *Server) aiStories(w http.ResponseWriter, r *http.Request) {
	limit, err := storyCount(r.URL.Query().Get("count"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	topic := r.URL.Query().Get("topic")
	if topic == "" {
		topic = defaultStoryTopic
	}
	s.serveRead(w, r, false, "useStoryTopicQuery", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "useStoryTopicQuery", map[string]any{"rest_id": topic, "limit": limit}, "", 0)
		}
		st, err := c.StoryTopic(topic, limit)
		return asRead(st, "", err)
	})
}

// storyCount reads ?count= for the story list: empty is defaultCount, any
// other value must be a whole number from 1 to maxStoryCount.
func storyCount(raw string) (int, error) {
	if raw == "" {
		return defaultCount, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxStoryCount {
		return 0, fmt.Errorf("count must be a whole number from 1 to %d", maxStoryCount)
	}
	return n, nil
}
