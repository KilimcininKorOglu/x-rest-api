package server

import (
	"net/http"
	"testing"
)

// TestUserActionsOnUnknownIDAreNotFound checks the replies x.com gave live for
// a user id with no account (follow 403 code 108, block 404 code 50, the other
// actions 404 code 34): each route answers 404 and leaves the account unlocked
// and enabled, because the caller named a user who does not exist and the
// account did nothing wrong. Another refusal, such as the follow limit (403
// code 161), keeps x.com's status.
func TestUserActionsOnUnknownIDAreNotFound(t *testing.T) {
	cases := []struct {
		method, url string
		status      int
		body        string
		want        int
	}{
		{http.MethodPost, "/v1/users/1/follow", 403, `{"errors":[{"code":108,"message":"Cannot find specified user."}]}`, 404},
		{http.MethodDelete, "/v1/users/1/follow", 404, `{"errors":[{"code":34,"message":"Sorry, that page does not exist."}]}`, 404},
		{http.MethodPost, "/v1/users/1/mute", 404, `{"errors":[{"code":34,"message":"Sorry, that page does not exist."}]}`, 404},
		{http.MethodDelete, "/v1/users/1/mute", 404, `{"errors":[{"code":34,"message":"Sorry, that page does not exist."}]}`, 404},
		{http.MethodPost, "/v1/users/1/block", 404, `{"errors":[{"code":50,"message":"User not found."}]}`, 404},
		{http.MethodDelete, "/v1/users/1/block", 404, `{"errors":[{"code":34,"message":"Sorry, that page does not exist."}]}`, 404},
		{http.MethodPost, "/v1/users/12/follow", 403, `{"errors":[{"code":161,"message":"You are unable to follow more people at this time."}]}`, 403},
	}
	for _, c := range cases {
		label := c.method + " " + c.url
		fake := &statusFake{status: c.status, body: c.body}
		s := statusServer(t, fake)
		if w := sendWrite(t, s, c.method, c.url, ""); w.Code != c.want || fake.calls != 1 {
			t.Errorf("%s: status %d after %d calls; want %d after 1", label, w.Code, fake.calls, c.want)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, label)
	}
}
