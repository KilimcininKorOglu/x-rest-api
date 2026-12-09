package server

import (
	"net/http"
	"path"
	"testing"
)

// documentedStatus returns the success status v1Routes documents for a route.
func documentedStatus(t *testing.T, s *Server, method, path string) int {
	t.Helper()
	for _, rt := range s.v1Routes() {
		if rt.Method == method && rt.Path == path {
			return rt.Status
		}
	}
	t.Fatalf("no route %s %s", method, path)
	return 0
}

// TestStateWritesAnswerTheDocumentedStatus checks a bookmark or pin write
// answers the success status its OpenAPI row documents, so a caller that
// follows the spec does not take a done write for a failure. These writes set
// a state and create no resource, so the documented status is 200, as for
// like, follow and mute.
func TestStateWritesAnswerTheDocumentedStatus(t *testing.T) {
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/tweets/{tweetId}/bookmark"},
		{http.MethodDelete, "/v1/tweets/{tweetId}/bookmark"},
		{http.MethodPost, "/v1/tweets/{tweetId}/pin"},
		{http.MethodDelete, "/v1/tweets/{tweetId}/pin"},
	} {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		want := documentedStatus(t, s, c.method, c.path)
		w := sendWrite(t, s, c.method, "/v1/tweets/20/"+path.Base(c.path), "")
		if want != http.StatusOK || w.Code != want || len(rec.ops) != 1 {
			t.Errorf("%s %s: documented %d, served %d, ops %v, body %s; want 200 documented and served, one x.com call",
				c.method, c.path, want, w.Code, rec.ops, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}
