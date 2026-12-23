package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// bodyReq is apiReq with a request body.
func bodyReq(method, target, body string, kv ...string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i+1 < len(kv); i += 2 {
		r.Header.Set(kv[i], kv[i+1])
	}
	return r
}

// serveRead sends a POST with body to the POST rows of v1Routes whose paths
// are in patterns, on a server with the one account alice and rec standing in
// for x.com.
func serveRead(t *testing.T, rec *opRecorder, patterns []string, url, body string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		for _, p := range patterns {
			if rt.Method == http.MethodPost && rt.Path == p {
				router.Method(rt.Method, rt.Path, rt.Handler)
			}
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, bodyReq(http.MethodPost, url, body, hdr...))
	return w, s
}

// TestEmptyBody checks an empty body means no options for a read and is a 400
// for a write.
func TestEmptyBody(t *testing.T) {
	var b keywordBody
	w := httptest.NewRecorder()
	if !readQuery(w, bodyReq(http.MethodPost, "/", ""), &b) || b.Q != "" {
		t.Errorf("read: refused with %s or decoded %+v; want the zero value", w.Body.String(), b)
	}
	w = httptest.NewRecorder()
	if readWrite(w, bodyReq(http.MethodPost, "/", ""), &b) || w.Code != http.StatusBadRequest {
		t.Errorf("write: status %d, want it refused with 400", w.Code)
	}
}

// TestDecodeBody checks a body that is not one JSON object of known fields with
// the right types is an error.
func TestDecodeBody(t *testing.T) {
	for _, body := range []string{
		`not json`,
		`{"q":1}`,
		`{"q":"a","cursor":"c"}`,
		`{"q":"a"} {"q":"b"}`,
		`{"q":"a"} x`,
		`[]`,
	} {
		var b keywordBody
		if err := decodeBody(strings.NewReader(body), &b); err == nil {
			t.Errorf("%s: no error; want one", body)
		}
	}
}
