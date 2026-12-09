package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// topicBody is a TopicByRestId reply in the shape x.com sends for a known topic;
// id is the base64 node id of "Topic:12".
const topicBody = `{"data":{"topic":{"description":"All about examples","following":true,` +
	`"icon_url":"https://example.com/topic.png","id":"VG9waWM6MTI=","name":"Example",` +
	`"not_interested":false,"topic_id":"12"}}}`

// unknownTopicBody is x.com's reply for a topic id it has no topic for: 200, no
// errors, an empty name and topic_id.
const unknownTopicBody = `{"data":{"topic":{"following":false,"id":"VG9waWM6MQ==","name":"",` +
	`"not_interested":false,"topic_id":""}}}`

// serveTopic sends url to the /v1/topics/{topicId} handler taken from v1Routes.
func serveTopic(t *testing.T, rec *opRecorder, url string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/topics/{topicId}" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestTopicRoute checks the route reads TopicByRestId with the topicId variable
// the x.com client sends and answers with the topic's fields.
func TestTopicRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: topicBody}
	w := serveTopic(t, rec, "/v1/topics/12")
	if len(rec.ops) != 1 || rec.ops[0] != "TopicByRestId" || rec.vars[0]["topicId"] != "12" {
		t.Fatalf("ops %v vars %v; want one TopicByRestId call with topicId 12", rec.ops, rec.vars)
	}
	var got struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	want := map[string]any{"id": "12", "name": "Example", "description": "All about examples",
		"icon_url": "https://example.com/topic.png", "following": true, "not_interested": false}
	for k, v := range want {
		if got.Data[k] != v {
			t.Errorf("%s = %v; want %v", k, got.Data[k], v)
		}
	}
}

// TestTopicRouteUnknownID checks an id x.com has no topic for is a 404, while
// the raw reply stays x.com's 200, as for other unknown ids.
func TestTopicRouteUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownTopicBody}
	if w := serveTopic(t, rec, "/v1/topics/1"); w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	if w := serveTopic(t, rec, "/v1/topics/1", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}

// TestTopicRouteRefusesBadID checks an id x.com answers with errors and no data
// is refused with 400 on both branches, and x.com is never asked.
func TestTopicRouteRefusesBadID(t *testing.T) {
	bad := []string{"abc", "12a", "-12", "%2B12", "%00", "9223372036854775808", "99999999999999999999"}
	for _, id := range bad {
		for _, accept := range []string{mediaJSON, mediaRaw} {
			rec := &opRecorder{t: t, body: topicBody}
			w := serveTopic(t, rec, "/v1/topics/"+id, "Accept", accept)
			if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
				t.Errorf("id %q (%s): status %d ops %v; want 400 and no upstream call", id, accept, w.Code, rec.ops)
			}
		}
	}
}

// TestTopicRouteRaw checks the raw media type returns x.com's reply for the
// same op and id.
func TestTopicRouteRaw(t *testing.T) {
	rec := &opRecorder{t: t, body: topicBody}
	w := serveTopic(t, rec, "/v1/topics/12", "Accept", mediaRaw)
	checkRawReply(t, "/v1/topics/12", w, rec, "TopicByRestId", map[string]any{"topicId": "12"})
}
