package server

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// bodyWrite is a write whose handler checks its own body: a valid body, the
// bodies that lack a required value, x.com's op and success reply, and a part
// of the answer the caller then gets.
type bodyWrite struct {
	method, url, body string
	incomplete        []string
	op, reply, want   string
}

const noteReply = `{"data":{"notetweet_create":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"50","legacy":{"id_str":"50","full_text":"hi"}}}}}}`

var bodyWrites = []bodyWrite{
	{http.MethodPost, "/v1/lists", `{"name":"News","description":"d","is_private":true}`,
		[]string{`{}`, `{"name":"","description":"d"}`},
		"CreateList", `{"data":{"list":{"id_str":"40"}}}`, `"id":"40"`},
	{http.MethodPost, "/v1/tweets/long", `{"text":"hi","reply_to":"20"}`,
		[]string{`{}`, `{"reply_to":"20"}`},
		"CreateNoteTweet", noteReply, `"50"`},
	{http.MethodPost, "/v1/me/drafts", `{"text":"hi"}`,
		[]string{`{}`, `{"text":"  "}`},
		"CreateDraftTweet", `{"data":{"tweet":{"rest_id":"60"}}}`, `"id":"60"`},
	{http.MethodPut, "/v1/me/username", `{"username":"alice_new"}`,
		[]string{`{}`, `{"username":""}`},
		"settings.json", `{}`, `username changed`},
	{http.MethodPut, "/v1/me/profile/image", `{"image_base64":"iVBO"}`,
		[]string{`{}`, `{"image_base64":""}`},
		"update_profile_image.json", `{}`, `image updated`},
	{http.MethodPut, "/v1/me/profile/banner", `{"banner_base64":"iVBO"}`,
		[]string{`{}`, `{"banner_base64":""}`},
		"update_profile_banner.json", `{}`, `banner updated`},
	{http.MethodPut, "/v1/me/password", `{"current_password":"old-secret","new_password":"new-secret"}`,
		[]string{`{}`, `{"current_password":"old-secret"}`, `{"new_password":"new-secret"}`},
		"change_password.json", `{}`, `password changed`},
	{http.MethodPost, "/v1/grok/chat", `{"conversation_id":"7","messages":[{"role":"user","content":"hi"}]}`,
		[]string{`{}`, `{"messages":[]}`, `{"conversation_id":"7"}`},
		"add_response.json", `{"result":{"message":"hello"}}`, `"message":"hello"`},
}

// TestBodyWritesRefuseAnIncompleteBody checks a write without a value it needs
// is a 400 before any account is used.
func TestBodyWritesRefuseAnIncompleteBody(t *testing.T) {
	for _, wr := range bodyWrites {
		rec := &opRecorder{t: t, anyRequest: true}
		s := writeIDServer(t, rec)
		for _, body := range wr.incomplete {
			expectRefused(t, s, rec, sendWrite(t, s, wr.method, wr.url, body), wr.method+" "+wr.url+" "+body)
			rec.ops = nil
		}
	}
}

// TestBodyWritesAnswerTheDocumentedStatus checks a write x.com carried out is
// sent once and answers the status its OpenAPI row documents.
func TestBodyWritesAnswerTheDocumentedStatus(t *testing.T) {
	for _, wr := range bodyWrites {
		rec := &opRecorder{t: t, body: wr.reply, anyRequest: true}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, wr.method, wr.url, wr.body)
		if want := documentedStatus(t, s, wr.method, wr.url); w.Code != want || !reflect.DeepEqual(rec.ops, []string{wr.op}) {
			t.Errorf("%s %s: status %d after %v, want %d after one %s", wr.method, wr.url, w.Code, rec.ops, want, wr.op)
		}
		expectMessage(t, w, wr.want, wr.method+" "+wr.url)
	}
}

// TestGrokChatWithoutAnAnswerIsABadGateway checks a 200 of x.com that holds no
// whole answer reaches the caller as a 502 that names x.com's report, with no
// part of the answer, and that the account stays in use.
func TestGrokChatWithoutAnAnswerIsABadGateway(t *testing.T) {
	fake := &statusFake{status: http.StatusOK, body: `{"result":{"message":"Hel"}}` + "\n" + `{"error":{"code":131,"message":"Internal error"}}`}
	s := statusServer(t, fake)
	w := sendWrite(t, s, http.MethodPost, "/v1/grok/chat", `{"conversation_id":"7","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusBadGateway || fake.calls != 1 || strings.Contains(w.Body.String(), "Hel") {
		t.Errorf("status %d after %d calls, body %s; want 502 after 1 without the part", w.Code, fake.calls, w.Body.String())
	}
	expectMessage(t, w, "Internal error", "grok chat")
	assertAccountUntouched(t, s)
}

// TestBodyWritesPassOnARefusal checks a write x.com refuses keeps x.com's
// status, is not repeated, and answers no password from the request.
func TestBodyWritesPassOnARefusal(t *testing.T) {
	for _, wr := range bodyWrites {
		fake := &statusFake{status: http.StatusTooManyRequests, body: "Rate limit exceeded"}
		s := statusServer(t, fake)
		w := sendWrite(t, s, wr.method, wr.url, wr.body)
		if w.Code != http.StatusTooManyRequests || fake.calls != 1 {
			t.Errorf("%s %s: status %d after %d calls, want 429 after 1", wr.method, wr.url, w.Code, fake.calls)
		}
		if strings.Contains(w.Body.String(), "-secret") {
			t.Errorf("%s %s: body %s shows a password", wr.method, wr.url, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}

// TestBodyWritesNeedWritesOn checks none of these writes reaches x.com while
// writes are off.
func TestBodyWritesNeedWritesOn(t *testing.T) {
	for _, wr := range bodyWrites {
		fake := &statusFake{status: http.StatusOK, body: wr.reply}
		s := statusServer(t, fake)
		if err := s.store.SetSetting(store.SettingEnableWrites, "false"); err != nil {
			t.Fatalf("turn writes off: %v", err)
		}
		if w := sendWrite(t, s, wr.method, wr.url, wr.body); w.Code != http.StatusForbidden || fake.calls != 0 {
			t.Errorf("%s %s: status %d after %d calls, want 403 after none", wr.method, wr.url, w.Code, fake.calls)
		}
		assertAccountUntouched(t, s)
	}
}

// TestCreateWritesSendTheirFields checks the fields whose loss changes what is
// published: a private list stays private, and a reply names the tweet it
// answers.
func TestCreateWritesSendTheirFields(t *testing.T) {
	for _, c := range []struct{ url, body, reply, field, want string }{
		{"/v1/lists", `{"name":"News","description":"d","is_private":true}`, `{"data":{"list":{"id_str":"40"}}}`, "isPrivate", "true"},
		{"/v1/lists", `{"name":"News","description":"d"}`, `{"data":{"list":{"id_str":"40"}}}`, "isPrivate", "false"},
		{"/v1/lists", `{"name":"News","description":"d"}`, `{"data":{"list":{"id_str":"40"}}}`, "name", "News"},
		{"/v1/lists", `{"name":"News","description":"d"}`, `{"data":{"list":{"id_str":"40"}}}`, "description", "d"},
		{"/v1/tweets/long", `{"text":"hi","reply_to":"20"}`, noteReply, "tweet_text", "hi"},
		{"/v1/tweets/long", `{"text":"hi","reply_to":"20"}`, noteReply, "reply", "map[exclude_reply_user_ids:[] in_reply_to_tweet_id:20]"},
		{"/v1/tweets/long", `{"text":"hi"}`, noteReply, "reply", "<nil>"},
	} {
		rec := &opRecorder{t: t, body: c.reply}
		sendWrite(t, writeIDServer(t, rec), http.MethodPost, c.url, c.body)
		if len(rec.vars) != 1 {
			t.Fatalf("%s: %d calls, want 1", c.url, len(rec.vars))
		}
		if got := fmt.Sprint(rec.vars[0][c.field]); got != c.want {
			t.Errorf("%s %s: sent %s %s, want %s", c.url, c.body, c.field, got, c.want)
		}
	}
}

// TestUserLookupsPickTheirCall checks a lookup by ids and one by handles each
// ask x.com once, with the call that takes them, and that users x.com does not
// know give an empty list.
func TestUserLookupsPickTheirCall(t *testing.T) {
	const (
		known   = `{"data":{"users":[{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"Alice"}}}]}}`
		unknown = `{"data":{"users":[{}]}}`
	)
	for _, path := range []string{"/v1/users/lookup", "/v1/users/identities"} {
		for _, c := range []struct{ body, op, reply, want string }{
			{`{"ids":["12"]}`, "UsersByRestIds", known, `"alice"`},
			{`{"handles":["@alice"]}`, "UsersByScreenNames", known, `"12"`},
			{`{"ids":["13"]}`, "UsersByRestIds", unknown, `"data":[]`},
			{`{"handles":["nobody"]}`, "UsersByScreenNames", unknown, `"data":[]`},
		} {
			rec := &opRecorder{t: t, body: c.reply}
			w, _ := serveRead(t, rec, []string{path}, path, c.body)
			if w.Code != http.StatusOK || !reflect.DeepEqual(rec.ops, []string{c.op}) {
				t.Errorf("%s %s: status %d after %v, want 200 after one %s", path, c.body, w.Code, rec.ops, c.op)
			}
			expectMessage(t, w, c.want, path+" "+c.body)
		}
	}
}
