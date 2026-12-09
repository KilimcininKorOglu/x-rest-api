package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"x-rest-api/internal/xapi"
)

// apiReq builds a test request with header name and value pairs, such as
// "Accept", mediaRaw or "X-Count", "1".
func apiReq(method, target string, kv ...string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(kv); i += 2 {
		r.Header.Set(kv[i], kv[i+1])
	}
	return r
}

// withMedia gives a request the media type a route's negotiation would have
// picked, for tests that call writeResult without a route.
func withMedia(r *http.Request, media string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), formatKey, reqFormat{media: media, count: defaultCount}))
}

// TestWriteCSV checks the CSV form: json tags as the header row, one row per
// record, and the next cursor in X-Next-Cursor, because CSV has no body field
// for it.
func TestWriteCSV(t *testing.T) {
	rec := httptest.NewRecorder()
	data := []xapi.XUser{
		{RestID: "1", ScreenName: "a", Name: "Alice", FollowersCount: 3},
		{RestID: "2", ScreenName: "b", Name: "Bob"},
	}
	writeResult(rec, withMedia(httptest.NewRequest("GET", "/v1/x", nil), mediaCSV), data, "CUR")
	if ct := rec.Header().Get("content-type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("content-type = %q", ct)
	}
	if rec.Header().Get("X-Next-Cursor") != "CUR" {
		t.Errorf("X-Next-Cursor = %q, want CUR", rec.Header().Get("X-Next-Cursor"))
	}
	body := rec.Body.String()
	if !strings.Contains(body, "rest_id,screen_name,name") {
		t.Errorf("header row missing json tags: %q", body)
	}
	if !strings.Contains(body, "1,a,Alice") {
		t.Errorf("row missing: %q", body)
	}
}

func TestWriteCSVRejectsNonSlice(t *testing.T) {
	rec := httptest.NewRecorder()
	if writeCSV(rec, map[string]any{"x": 1}) {
		t.Error("writeCSV should return false for a non-slice payload")
	}
}

// TestWriteResultCursorInEveryFormat checks the plan's rule that X-Next-Cursor
// is sent whatever the format, and that JSON also keeps next_cursor in the body.
func TestWriteResultCursorInEveryFormat(t *testing.T) {
	data := []xapi.Tweet{{RestID: "1", UserScreenName: "alice", Text: "hi"}}
	for _, media := range []string{mediaJSON, mediaCSV, mediaRSS, mediaRaw} {
		rec := httptest.NewRecorder()
		writeResult(rec, withMedia(httptest.NewRequest("GET", "/v1/users/alice/tweets", nil), media), data, "NEXT")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", media, rec.Code)
		}
		if got := rec.Header().Get("X-Next-Cursor"); got != "NEXT" {
			t.Errorf("%s: X-Next-Cursor = %q, want NEXT", media, got)
		}
		if ct := rec.Header().Get("content-type"); !strings.HasPrefix(ct, media) {
			t.Errorf("%s: content-type = %q", media, ct)
		}
	}
	rec := httptest.NewRecorder()
	writeResult(rec, withMedia(httptest.NewRequest("GET", "/v1/x", nil), mediaJSON), data, "NEXT")
	if !strings.Contains(rec.Body.String(), `"next_cursor":"NEXT"`) {
		t.Errorf("JSON body lost next_cursor: %s", rec.Body.String())
	}
}

// TestWriteRawWrapsReply checks the raw form: x.com's reply under data, with
// the raw media type and no next_cursor in the body.
func TestWriteRawWrapsReply(t *testing.T) {
	rec := httptest.NewRecorder()
	writeResult(rec, withMedia(httptest.NewRequest("GET", "/v1/x", nil), mediaRaw), map[string]any{"data": map[string]any{"user": 1}}, "")
	if ct := rec.Header().Get("content-type"); !strings.HasPrefix(ct, mediaRaw) {
		t.Errorf("content-type = %q, want %s", ct, mediaRaw)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"data":{"data":{"user":1}}}` {
		t.Errorf("body = %s", got)
	}
}
