package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tooBigID is a digit string past the int64 range. x.com answers a batch that
// holds it with strconv.ParseInt "value out of range" and returns no item, the
// valid ids included (measured on UsersByRestIds).
const tooBigID = "1234567890123456789012345"

// TestValidID covers the ids x.com can parse: decimal digits in the int64
// range. The bounds are int64's own (9223372036854775807 is the largest).
func TestValidID(t *testing.T) {
	cases := map[string]bool{
		"12":                  true,
		"20":                  true,
		"9223372036854775807": true,
		"9223372036854775808": false,
		tooBigID:              false,
		"abc":                 false,
		"-5":                  false,
		"+5":                  false,
		"1.5":                 false,
		"":                    false,
		" 12":                 false,
		"12a":                 false,
	}
	for in, want := range cases {
		if got := validID(in); got != want {
			t.Errorf("validID(%q) = %v, want %v", in, got, want)
		}
	}
}

// TestIDRoutesRefuseBadIDs checks every route whose ?ids= goes to x.com as one
// batch answers 400 before any account or upstream call: the zero Server has
// no pool, so reaching the upstream path would not return 400. Measured: one
// bad value in the batch made x.com return no item for the valid ids.
func TestIDRoutesRefuseBadIDs(t *testing.T) {
	routes := map[string]func(*Server, http.ResponseWriter, *http.Request){
		"/v1/users/by":      (*Server).usersByIDs,
		"/v1/users/resolve": (*Server).usersResolve,
		"/v1/tweets/by":     (*Server).tweetsByIDs,
	}
	for path, h := range routes {
		for _, ids := range []string{"abc", "12,abc", "12,-5", "12," + tooBigID, "12,1.5"} {
			s := &Server{}
			w := httptest.NewRecorder()
			h(s, w, httptest.NewRequest(http.MethodGet, path+"?ids="+ids, nil))
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "numeric ids") {
				t.Errorf("%s?ids=%s: status %d body %s, want 400 numeric ids", path, ids, w.Code, w.Body.String())
			}
		}
	}
}
