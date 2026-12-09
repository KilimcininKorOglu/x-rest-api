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

// TestDecodeQuery checks the read body rules: an empty body is the zero value,
// and a body that is not one JSON object of known fields with the right types
// is an error.
func TestDecodeQuery(t *testing.T) {
	var empty keywordBody
	if err := decodeQuery(strings.NewReader(""), &empty); err != nil || empty.Q != "" {
		t.Errorf("empty body: %v, %+v; want no error and the zero value", err, empty)
	}
	for _, body := range []string{
		`not json`,
		`{"q":1}`,
		`{"q":"a","cursor":"c"}`,
		`{"q":"a"} {"q":"b"}`,
		`{"q":"a"} x`,
		`[]`,
	} {
		var b keywordBody
		if err := decodeQuery(strings.NewReader(body), &b); err == nil {
			t.Errorf("%s: no error; want one", body)
		}
	}
}
