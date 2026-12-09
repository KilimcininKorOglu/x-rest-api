package server

import (
	"net/http"
	"reflect"
	"testing"
)

const replySettingsURL = "/v1/tweets/20/reply-settings"

// TestReplySettingsReachXcom checks a limit is sent as ConversationControlChange
// with the mode the web client uses for it, and "everyone" as
// ConversationControlDelete, each answering 200.
func TestReplySettingsReachXcom(t *testing.T) {
	cases := []struct {
		setting, op string
		vars        map[string]any
	}{
		{"following", "ConversationControlChange", map[string]any{"tweet_id": "20", "mode": "Community"}},
		{"subscribers", "ConversationControlChange", map[string]any{"tweet_id": "20", "mode": "Subscribers"}},
		{"everyone", "ConversationControlDelete", map[string]any{"tweet_id": "20"}},
	}
	for _, c := range cases {
		rec := &opRecorder{t: t, body: `{"data":{"tweet_conversation_control_put":"Done","tweet_conversation_control_delete":"Done"}}`}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, http.MethodPut, replySettingsURL, `{"reply_settings":"`+c.setting+`"}`)
		if w.Code != http.StatusOK || len(rec.ops) != 1 || rec.ops[0] != c.op || !reflect.DeepEqual(rec.vars[0], c.vars) {
			t.Errorf("%s: status %d ops %v vars %v; want 200 and %s %v", c.setting, w.Code, rec.ops, rec.vars, c.op, c.vars)
		}
		assertAccountUntouched(t, s)
	}
}

// TestReplySettingsRefuseBadBodies checks a value x.com would answer with HTTP
// 422, a missing value and a body that is not JSON get 400 with no x.com call.
func TestReplySettingsRefuseBadBodies(t *testing.T) {
	for _, body := range []string{`{`, `{}`, `{"reply_settings":""}`, `{"reply_settings":"Community"}`, `{"reply_settings":"Everyone"}`, `{"reply_settings":"premium"}`} {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, http.MethodPut, replySettingsURL, body), body)
		if w := sendReadOnlyMethod(s, http.MethodPut, replySettingsURL, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s with a read-only key: status %d; want 400", body, w.Code)
		}
	}
	rec := &opRecorder{t: t, body: `{"data":{}}`}
	s := writeIDServer(t, rec)
	if w := sendReadOnlyMethod(s, http.MethodPut, replySettingsURL, `{"reply_settings":"verified"}`); w.Code != http.StatusForbidden || len(rec.ops) != 0 {
		t.Errorf("valid value with a read-only key: status %d ops %v; want 403 and no x.com call", w.Code, rec.ops)
	}
	assertAccountUntouched(t, s)
}

// TestReplySettingsUpstreamErrors checks the replies x.com gave live: an id
// that names no tweet is 404 and another account's tweet is 403, and neither
// disables or locks the account.
func TestReplySettingsUpstreamErrors(t *testing.T) {
	cases := map[string]int{
		`{"data":{},"errors":[{"code":214,"kind":"Validation","extensions":{"code":214,"kind":"Validation"},"message":"BadRequest: Tweet not found"}]}`:             http.StatusNotFound,
		`{"data":{},"errors":[{"code":37,"kind":"Permissions","extensions":{"code":37,"kind":"Permissions"},"message":"Authorization: Viewer is not the author"}]}`: http.StatusForbidden,
	}
	for body, want := range cases {
		for _, setting := range []string{"mentionedUsers", "everyone"} {
			rec := &opRecorder{t: t, body: body}
			s := writeIDServer(t, rec)
			if w := sendWrite(t, s, http.MethodPut, replySettingsURL, `{"reply_settings":"`+setting+`"}`); w.Code != want {
				t.Errorf("%s with %s: status %d; want %d", setting, body, w.Code, want)
			}
			assertAccountUntouched(t, s)
		}
	}
}

// TestCreateTweetTakesReplySettings checks POST /v1/tweets sends the
// reply_settings value as conversation_control and refuses an unknown value
// with 400 before any account is used.
func TestCreateTweetTakesReplySettings(t *testing.T) {
	const created = `{"data":{"create_tweet":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"40","legacy":{"full_text":"hi"}}}}}}`
	rec := &opRecorder{t: t, body: created}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"hi","reply_settings":"verified"}`)
	if want := map[string]any{"mode": "Verified"}; w.Code != http.StatusCreated || len(rec.vars) != 1 || !reflect.DeepEqual(rec.vars[0]["conversation_control"], want) {
		t.Errorf("status %d vars %v; want 201 and conversation_control %v", w.Code, rec.vars, want)
	}
	rec = &opRecorder{t: t, body: created}
	s = writeIDServer(t, rec)
	expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"hi","reply_settings":"ByInvitation"}`), "POST /v1/tweets with x.com's mode name")
	if w := sendReadOnlyMethod(s, http.MethodPost, "/v1/tweets", `{"text":"hi","reply_settings":"ByInvitation"}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown reply_settings with a read-only key: status %d; want 400 before the key check", w.Code)
	}
}
