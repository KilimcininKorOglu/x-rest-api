package xapi

import (
	"encoding/json"
	"path"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// varsRecorder answers every request with one body and records each op name
// and its GraphQL variables.
type varsRecorder struct {
	bodyClient
	t    *testing.T
	ops  []string
	vars []map[string]any
}

func (r *varsRecorder) Do(req *http.Request) (*http.Response, error) {
	var vars map[string]any
	if err := json.Unmarshal([]byte(req.URL.Query().Get("variables")), &vars); err != nil {
		r.t.Fatalf("variables of %s: %v", req.URL, err)
	}
	r.ops = append(r.ops, path.Base(req.URL.Path))
	r.vars = append(r.vars, vars)
	return r.bodyClient.Do(req)
}

// TestFollowersYouKnow checks the followers a user shares with the account are
// read through the FollowersYouKnow op with the user's id, and parsed as users.
func TestFollowersYouKnow(t *testing.T) {
	rec := &varsRecorder{t: t}
	rec.body = userTimelineFixture
	c := NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	got, next, err := c.FollowersYouKnow("12", 1, "")
	if err != nil {
		t.Fatalf("FollowersYouKnow: %v", err)
	}
	if len(rec.ops) != 1 || len(got) != 1 {
		t.Fatalf("requests = %d, users = %d; want 1 and 1", len(rec.ops), len(got))
	}
	checkFields(t, []fieldCheck{
		{"op", rec.ops[0], "FollowersYouKnow"},
		{"userId", rec.vars[0]["userId"], "12"},
		{"user", got[0].RestID, "9"},
		{"handle", got[0].ScreenName, "bob"},
		{"next", next, "UCURSOR"},
	})
}
