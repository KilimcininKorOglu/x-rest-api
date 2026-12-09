package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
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

// lookupRoutes are the batch lookups whose ids go to x.com as one batch.
var lookupRoutes = map[string]func(*Server, http.ResponseWriter, *http.Request){
	"/v1/users/lookup":     (*Server).usersByIDs,
	"/v1/users/identities": (*Server).usersResolve,
	"/v1/tweets/lookup":    (*Server).tweetsByIDs,
}

// sendLookup sends body to h on the zero Server, which has no pool, so a
// request that reached the upstream path would not return 400.
func sendLookup(h func(*Server, http.ResponseWriter, *http.Request), path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h(&Server{}, w, bodyReq(http.MethodPost, path, body))
	return w
}

// TestIDRoutesRefuseBadIDs checks every batch lookup answers 400 naming
// numeric ids before any account or upstream call. Measured: one bad value in
// the batch made x.com return no item for the valid ids.
func TestIDRoutesRefuseBadIDs(t *testing.T) {
	for path, h := range lookupRoutes {
		for _, ids := range []string{`["abc"]`, `["12","abc"]`, `["12","-5"]`, `["12","` + tooBigID + `"]`, `["12","1.5"]`, `["12","1 3"]`} {
			w := sendLookup(h, path, `{"ids":`+ids+`}`)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "numeric ids") {
				t.Errorf("%s ids %s: status %d body %s, want 400 numeric ids", path, ids, w.Code, w.Body.String())
			}
		}
	}
}

// TestLookupRoutesRefuseBadBodies checks a batch lookup refuses, before any
// upstream call, a body x.com would cut or misread: more than 100 ids (x.com
// takes 100 per batch, and the rest were dropped without a word), no ids,
// handles given beside ids, and a body that is not the documented JSON.
func TestLookupRoutesRefuseBadBodies(t *testing.T) {
	ids := make([]string, maxLookup+1)
	for i := range ids {
		ids[i] = `"` + strconv.Itoa(i+1) + `"`
	}
	tooMany := `{"ids":[` + strings.Join(ids, ",") + `]}`
	bodies := []string{tooMany, ``, `{}`, `{"ids":[]}`, `{"ids":"12"}`, `{"ids":[12]}`, `{"id":["12"]}`, `not json`}
	for path, h := range lookupRoutes {
		for _, body := range bodies {
			if w := sendLookup(h, path, body); w.Code != http.StatusBadRequest {
				t.Errorf("%s %.30s: status %d body %s, want 400", path, body, w.Code, w.Body.String())
			}
		}
	}
	for _, path := range []string{"/v1/users/lookup", "/v1/users/identities"} {
		if w := sendLookup(lookupRoutes[path], path, `{"ids":["12"],"handles":["alice"]}`); w.Code != http.StatusBadRequest {
			t.Errorf("%s with ids and handles: status %d, want 400", path, w.Code)
		}
	}
}
