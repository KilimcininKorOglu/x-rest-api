package server

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// bigBody is a write route that takes more than the 64 KiB of the others: its
// documented limit in bytes and a valid body whose %s grows.
type bigBody struct {
	method, url string
	limit       int
	body        string
}

var bigBodies = []bigBody{
	{http.MethodPost, "/v1/tweets/long", 1 << 20, `{"text":"%s"}`},
	{http.MethodPost, "/v1/grok/chat", 1 << 20, `{"conversation_id":"7","messages":[{"role":"user","content":"%s"}]}`},
	{http.MethodPut, "/v1/me/profile/image", 8 << 20, `{"image_base64":"%s"}`},
	{http.MethodPut, "/v1/me/profile/banner", 8 << 20, `{"banner_base64":"%s"}`},
}

// bodyLimit returns the documented body limit of a write route.
func bodyLimit(rt apiRoute) int {
	for _, b := range bigBodies {
		if b.method == rt.Method && b.url == rt.Path {
			return b.limit
		}
	}
	return 64 << 10
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestWriteBodiesAreBounded checks every write that takes a JSON body refuses
// one over its limit, one with a field it does not know and one with a second
// value, without a call to x.com. The routes come from v1Routes, so a new write
// is checked too.
func TestWriteBodiesAreBounded(t *testing.T) {
	rec := &opRecorder{t: t, body: `{"data":{}}`, anyRequest: true}
	s := writeIDServer(t, rec)
	checked := 0
	for _, rt := range s.v1Routes() {
		if !rt.write || rt.RequestBody == nil {
			continue
		}
		checked++
		for want, body := range map[string]string{
			"larger than":              strings.Repeat(" ", bodyLimit(rt)) + `{}`,
			"unknown field":            `{"no_such_field":1}`,
			"more than one JSON value": `{} {}`,
		} {
			w := sendWrite(t, s, rt.Method, pathParam.ReplaceAllString(rt.Path, "7"), body)
			label := rt.Method + " " + rt.Path + ", " + want
			expectRefused(t, s, rec, w, label)
			expectMessage(t, w, want, label)
			rec.ops = nil
		}
	}
	if checked == 0 {
		t.Fatal("no write route with a body was checked")
	}
}

func expectMessage(t *testing.T, w *httptest.ResponseRecorder, want, label string) {
	t.Helper()
	if !strings.Contains(w.Body.String(), want) {
		t.Errorf("%s: body %s does not name the reason", label, w.Body.String())
	}
}

// TestReadOnlyKeyCannotSendALargeBody checks the limit holds for a key that may
// not write, because the body is read before the key's write permission.
func TestReadOnlyKeyCannotSendALargeBody(t *testing.T) {
	rec := &opRecorder{t: t, anyRequest: true}
	s := writeIDServer(t, rec)
	w := sendReadOnlyMethod(s, http.MethodPost, "/v1/tweets", strings.Repeat(" ", 64<<10)+`{"text":"hi"}`)
	expectRefused(t, s, rec, w, "read-only key")
	expectMessage(t, w, "larger than", "read-only key")
}

// TestMisspelledTweetFieldPostsNothing checks a misspelled field is refused:
// ignored, "replyto" would publish the reply as a tweet of its own.
func TestMisspelledTweetFieldPostsNothing(t *testing.T) {
	for _, body := range []string{
		`{"text":"hi","replyto":"20"}`,
		`{"text":"q","poll":{"choices":["a","b"],"minutes":60}}`,
	} {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, "/v1/tweets", body), body)
	}
}

// TestLargeWriteBodiesReachX checks a body as large as the route's own limit is
// sent: an image, a 25,000-character tweet in \u escapes and a long chat do not
// fit in 64 KiB.
func TestLargeWriteBodiesReachX(t *testing.T) {
	for _, b := range bigBodies {
		rec := &opRecorder{t: t, body: `{"data":{}}`, anyRequest: true}
		s := writeIDServer(t, rec)
		fill := strings.Repeat("A", b.limit-len(b.body)+len("%s"))
		w := sendWrite(t, s, b.method, b.url, strings.Replace(b.body, "%s", fill, 1))
		if w.Code == http.StatusBadRequest || len(rec.ops) == 0 {
			t.Errorf("%s %s: status %d, x.com calls %v, body %.200s; want the write sent", b.method, b.url, w.Code, rec.ops, w.Body.String())
		}
	}
}
