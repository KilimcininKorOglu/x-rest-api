package server

import (
	"fmt"
	"net/http"
	"testing"
)

// replyWrites are the writes whose x.com reply holds no result field to check,
// so only the errors and data of the reply say whether x.com carried them out.
var replyWrites = []idWrite{
	{http.MethodPatch, "/v1/lists/40", `{"name":"x"}`},
	{http.MethodDelete, "/v1/lists/40", ""},
	{http.MethodPost, "/v1/lists/40/members", `{"user_id":"12"}`},
	{http.MethodDelete, "/v1/lists/40/members/12", ""},
	{http.MethodPost, "/v1/lists/40/mute", ""},
	{http.MethodDelete, "/v1/lists/40/mute", ""},
	{http.MethodDelete, "/v1/tweets/40", ""},
	{http.MethodPost, "/v1/tweets/40/like", ""},
	{http.MethodDelete, "/v1/tweets/40/like", ""},
	{http.MethodPost, "/v1/tweets/40/retweet", ""},
	{http.MethodDelete, "/v1/tweets/40/retweet", ""},
	{http.MethodPost, "/v1/tweets/40/bookmark", ""},
	{http.MethodDelete, "/v1/tweets/40/bookmark", ""},
	{http.MethodPost, "/v1/tweets/40/pin", ""},
	{http.MethodDelete, "/v1/tweets/40/pin", ""},
	{http.MethodDelete, "/v1/me/scheduled-tweets/40", ""},
}

// sendReplyWrite sends wr to a server whose x.com answers body, and returns the
// status and the server.
func sendReplyWrite(t *testing.T, wr idWrite, body string) (int, *Server) {
	t.Helper()
	rec := &opRecorder{t: t, body: body}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, wr.method, wr.url, wr.body)
	if len(rec.ops) != 1 {
		t.Errorf("%s %s: ops %v, want one x.com call", wr.method, wr.url, rec.ops)
	}
	return w.Code, s
}

// assertNoLocks checks no account was locked on any op.
func assertNoLocks(t *testing.T, s *Server, label string) {
	t.Helper()
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("read locks: %v", err)
	}
	if len(locks) != 0 {
		t.Errorf("%s: locks %v, want none", label, locks)
	}
}

// TestWritesAnswerUnknownIDWith404 checks a write x.com answers with error 34 or
// 144 and no data (measured for an unknown tweet or list id) is a 404 that
// leaves the account enabled and unlocked. Before, the write answered success.
func TestWritesAnswerUnknownIDWith404(t *testing.T) {
	for _, code := range []int{34, 144} {
		body := fmt.Sprintf(`{"data":{},"errors":[{"code":%d,"message":"_Missing: Sorry that page does not exist"}]}`, code)
		for _, wr := range replyWrites {
			status, s := sendReplyWrite(t, wr, body)
			label := fmt.Sprintf("%s %s code %d", wr.method, wr.url, code)
			if status != http.StatusNotFound {
				t.Errorf("%s: status %d, want 404", label, status)
			}
			assertAccountUntouched(t, s)
			assertNoLocks(t, s, label)
		}
	}
}

// TestWritesAnswerOtherReplyErrorWith502 checks a write reply with any other
// error and no data is a failure, not a success.
func TestWritesAnswerOtherReplyErrorWith502(t *testing.T) {
	body := `{"data":{"__typename":"Mutation"},"errors":[{"code":214,"message":"BadRequest: strconv.ParseInt"}]}`
	for _, wr := range replyWrites {
		if status, _ := sendReplyWrite(t, wr, body); status != http.StatusBadGateway {
			t.Errorf("%s %s: status %d, want 502", wr.method, wr.url, status)
		}
	}
}

// TestWritesAnswerPermissionErrorWith403 checks a write x.com refuses under the
// Permissions kind (code 37, measured on bookmark folder writes for an account
// without the feature) is a 403, as the same error is on raw reads, and leaves
// the account enabled and unlocked: the account works, it lacks the feature.
func TestWritesAnswerPermissionErrorWith403(t *testing.T) {
	body := `{"data":{},"errors":[{"code":37,"extensions":{"code":37,"kind":"Permissions","name":"AuthorizationError"},"kind":"Permissions","message":"Authorization: User is not authorized"}]}`
	for _, wr := range replyWrites {
		status, s := sendReplyWrite(t, wr, body)
		label := wr.method + " " + wr.url
		if status != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", label, status)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, label)
	}
}

// TestWritesAcceptReplyWithDataAndErrors checks a reply that carries data is a
// success even with errors: x.com answers a list update it carried out with
// error 214 and the updated list (measured).
func TestWritesAcceptReplyWithDataAndErrors(t *testing.T) {
	body := `{"data":{"list":{"id_str":"40","name":"x"}},"errors":[{"code":214,"message":"BadRequest: DecodeException"}]}`
	for _, wr := range replyWrites {
		if status, _ := sendReplyWrite(t, wr, body); status >= 300 {
			t.Errorf("%s %s: status %d, want success", wr.method, wr.url, status)
		}
	}
}
