package server

import (
	"net/http"
	"strings"
	"testing"
)

// invalidSearchBody is x.com's 200 reply to a query with no search term
// (measured for "", "OR" and "-"): an emptied page and a client Validation error.
const invalidSearchBody = `{"data":{"search_by_raw_query":{"search_timeline":{}}},"errors":[{"code":214,` +
	`"extensions":{"code":214,"kind":"Validation","name":"BadRequestError","source":"Client"},"kind":"Validation",` +
	`"message":"BadRequest: SearchQueryParsingException(ERROR_EMPTY_QUERY)","name":"BadRequestError",` +
	`"path":["search_by_raw_query","search_timeline"],"source":"Client"}]}`

// TestSearchRejectedAsInvalidLocksNoAccount checks a search x.com rejects as the
// caller's mistake is a 400 that leaves the account enabled and unlocked, raw
// included. Before, it read as a refusal and cooled the account for 15 minutes.
// The request rotates (no X-Account), because only a rotating read takes a lock.
func TestSearchRejectedAsInvalidLocksNoAccount(t *testing.T) {
	const url = "/v1/tweets/search"
	for _, accept := range []string{mediaJSON, mediaRaw} {
		w, s := serveRead(t, &opRecorder{t: t, body: invalidSearchBody}, []string{url}, url, `{"q":"OR"}`, "Accept", accept)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s (%s): status %d body %s; want 400", url, accept, w.Code, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, url)
	}
}

// TestSearchRefusesBadBodies checks the tweet and user searches refuse, before
// any request to x.com, a body with no search criterion, a negative minimum
// (x.com reads min_faves:-1 as no filter), a misspelled filter that would
// otherwise be dropped without a word, a list sent as text, and a body that is
// not the documented JSON.
func TestSearchRefusesBadBodies(t *testing.T) {
	bodies := []string{``, `{}`, `{"q":"  "}`, `{"min_faves":-1}`, `{"q":"go","min_retweets":-5}`,
		`{"q":"go","from_user":["alice"]}`, `{"from":"alice"}`, `{"q":"go","verified":"yes"}`, `{"q":"go"`,
		`{"q":"go"} {"q":"rust"}`}
	for _, url := range []string{"/v1/tweets/search", "/v1/users/search"} {
		for _, body := range bodies {
			rec := &opRecorder{t: t}
			w, s := serveRead(t, rec, []string{url}, url, body)
			if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
				t.Errorf("%s %s: status %d ops %v; want 400 and no upstream call", url, body, w.Code, rec.ops)
			}
			assertAccountUntouched(t, s)
			assertNoLocks(t, s, url)
		}
	}
}

// TestSearchBuildsTheQuery checks the body filters reach x.com as the rawQuery
// operators the x.com search page writes, after q, with min_likes winning over
// min_faves, and that the read rotates with no X-Account and no write gate.
func TestSearchBuildsTheQuery(t *testing.T) {
	rec := &opRecorder{t: t}
	body := `{"q":"golang","from":["alice"," bob "],"min_faves":3,"min_likes":7,"has_links":true,"lang":"en","product":"Top"}`
	w, s := serveRead(t, rec, []string{"/v1/tweets/search"}, "/v1/tweets/search", body)
	if w.Code != http.StatusOK || len(rec.ops) != 1 || rec.ops[0] != "SearchTimeline" {
		t.Fatalf("status %d ops %v body %s; want 200 after one SearchTimeline", w.Code, rec.ops, w.Body.String())
	}
	q, ok := rec.vars[0]["rawQuery"].(string)
	if !ok {
		t.Fatalf("rawQuery %#v; want a string", rec.vars[0]["rawQuery"])
	}
	for _, part := range []string{"golang", "(from:alice OR from:bob)", "min_faves:7", "filter:links", "lang:en"} {
		if !strings.Contains(q, part) {
			t.Errorf("rawQuery %q lacks %q", q, part)
		}
	}
	if strings.Contains(q, "min_faves:3") || rec.vars[0]["product"] != "Top" {
		t.Errorf("rawQuery %q product %v; want min_likes to win and product Top", q, rec.vars[0]["product"])
	}
	assertAccountUntouched(t, s)
}
