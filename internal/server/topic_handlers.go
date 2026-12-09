package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// topicInfo returns a topic's name, description and icon (TopicByRestId). The id
// is checked before any account is picked, because x.com answers a malformed id
// with errors and no data, which the raw branch would pass on as a 502.
func (s *Server) topicInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "topicId")
	if err := xapi.CheckTopicID(id); err != nil {
		fail(w, r, err)
		return
	}
	s.serveRead(w, r, false, "TopicByRestId", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "TopicByRestId", map[string]any{"topicId": id}, "", 0)
		}
		t, err := c.TopicInfo(id)
		if err == nil && t == nil {
			return nil, "", errNotFound
		}
		return t, "", err
	})
}
