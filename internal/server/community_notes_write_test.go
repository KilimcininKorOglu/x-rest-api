package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// The rules below come from x.com's note and rating forms in the web client:
// the classification picks the tag list, at least one tag is needed, the text is
// at most 280 characters counted after NFC with a link as one, and a write the
// account may not make comes back as a result of type BirdwatchError.

// noteBody is a create-note body with the given text.
func noteBody(t *testing.T, text string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"tweet_id": "12", "classification": "MisinformedOrPotentiallyMisleading",
		"tags": []string{"FactualError"}, "text": text,
	})
	if err != nil {
		t.Fatalf("encode note body: %v", err)
	}
	return string(b)
}

const ratingBody = `{"tweet_id":"12","helpfulness":"Helpful","helpful_tags":["Clear"]}`

// TestCreateCommunityNoteSendsTheNote checks the body reaches x.com as the
// form sends it: the tags under the classification's own list, the other list
// empty, the text as summary.
func TestCreateCommunityNoteSendsTheNote(t *testing.T) {
	cases := []struct {
		class, tag, tagsKey, emptyKey string
	}{
		{"MisinformedOrPotentiallyMisleading", "MissingImportantContext", "misleading_tags", "not_misleading_tags"},
		{"NotMisleading", "PersonalOpinion", "not_misleading_tags", "misleading_tags"},
	}
	for _, c := range cases {
		rec := &opRecorder{t: t, body: `{"data":{"birdwatchnote_create_v2":{"rest_id":"77"}}}`}
		s := writeIDServer(t, rec)
		body := fmt.Sprintf(`{"tweet_id":"12","classification":%q,"tags":[%q],"text":"See example.com","trustworthy_sources":true}`, c.class, c.tag)
		w := sendWrite(t, s, http.MethodPost, "/v1/community-notes", body)
		if w.Code != http.StatusCreated || len(rec.ops) != 1 || rec.ops[0] != "BirdwatchCreateNote" {
			t.Fatalf("%s: status %d ops %v body %s, want 201 and one BirdwatchCreateNote", c.class, w.Code, rec.ops, w.Body.String())
		}
		checkNoteVars(t, rec.vars[0], c.class, c.tag, c.tagsKey, c.emptyKey)
		if !strings.Contains(w.Body.String(), `"rest_id":"77"`) {
			t.Errorf("%s: body %s, want x.com's result", c.class, w.Body.String())
		}
	}
}

// checkNoteVars checks the variables of one BirdwatchCreateNote call.
func checkNoteVars(t *testing.T, vars map[string]any, class, tag, tagsKey, emptyKey string) {
	t.Helper()
	want := map[string]any{
		"classification": class, tagsKey: []any{tag}, emptyKey: []any{},
		"summary": "See example.com", "trustworthy_sources": true,
	}
	if vars["tweet_id"] != "12" || vars["is_media_note"] != false || !reflect.DeepEqual(vars["data_v1"], want) {
		t.Errorf("%s: vars %v, want tweet_id 12, is_media_note false and data_v1 %v", class, vars, want)
	}
}

// TestRateCommunityNoteSendsTheRating checks the rating reaches x.com with the
// note id from the path, both tag lists (the empty one as []) and the web
// client's source_platform and for_live_note.
func TestRateCommunityNoteSendsTheRating(t *testing.T) {
	rec := &opRecorder{t: t, body: `{"data":{"birdwatchnote_rate_v3":{"__typename":"BirdwatchRating"}}}`}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/community-notes/40/rating", ratingBody)
	if w.Code != http.StatusOK || len(rec.ops) != 1 || rec.ops[0] != "BirdwatchCreateRating" {
		t.Fatalf("status %d ops %v body %s, want 200 and one BirdwatchCreateRating", w.Code, rec.ops, w.Body.String())
	}
	vars := rec.vars[0]
	want := map[string]any{
		"note_id": "40", "tweet_id": "12", "source_platform": "BirdwatchWeb", "for_live_note": false,
		"data_v2": map[string]any{"helpfulness_level": "Helpful", "helpful_tags": []any{"Clear"}, "not_helpful_tags": []any{}},
	}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("vars %v, want %v", vars, want)
	}
}

// noteWrite is one Community Notes write and the field x.com answers it under.
type noteWrite struct{ method, url, body, field string }

// noteWrites lists the four writes; it is built per test because the note body
// needs t.
func noteWrites(t *testing.T) []noteWrite {
	return []noteWrite{
		{http.MethodPost, "/v1/community-notes", noteBody(t, "See example.com"), "birdwatchnote_create_v2"},
		{http.MethodPost, "/v1/community-notes/40/rating", ratingBody, "birdwatchnote_rate_v3"},
		{http.MethodDelete, "/v1/community-notes/40", "", "birdwatchnote_delete"},
		{http.MethodDelete, "/v1/community-notes/40/rating", "", "birdwatchnote_rating_delete"},
	}
}

// sendNoteWrite sends wr to a server whose x.com answers reply, checks the
// status, and checks the account stays enabled with no lock.
func sendNoteWrite(t *testing.T, wr noteWrite, reply string, status int) string {
	t.Helper()
	rec := &opRecorder{t: t, body: reply}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, wr.method, wr.url, wr.body)
	if w.Code != status || len(rec.ops) != 1 {
		t.Errorf("%s %s reply %s: status %d ops %v body %s, want %d after one x.com call", wr.method, wr.url, reply, w.Code, rec.ops, w.Body.String(), status)
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, wr.url)
	return w.Body.String()
}

// TestNoteWritesRefusedByXAre403 checks a BirdwatchError result is a 403 that
// leaves the account enabled and unlocked, because the cookie works. The error
// code is one the web client's note form handles.
func TestNoteWritesRefusedByXAre403(t *testing.T) {
	for _, wr := range noteWrites(t) {
		reply := fmt.Sprintf(`{"data":{%q:{"type":"BirdwatchError","error_code":"NoVerifiedPhoneNumber"}}}`, wr.field)
		if body := sendNoteWrite(t, wr, reply, http.StatusForbidden); !strings.Contains(body, "NoVerifiedPhoneNumber") {
			t.Errorf("%s %s: body %s, want the error code", wr.method, wr.url, body)
		}
	}
}

// TestNoteWritesNeedTheirResult checks a reply without the write's result is a
// 502, not a success: nothing in it says x.com carried the write out.
func TestNoteWritesNeedTheirResult(t *testing.T) {
	for _, wr := range noteWrites(t) {
		sendNoteWrite(t, wr, `{"data":{}}`, http.StatusBadGateway)
		sendNoteWrite(t, wr, `{"data":{"other":{"rest_id":"77"}}}`, http.StatusBadGateway)
		sendNoteWrite(t, wr, fmt.Sprintf(`{"data":{%q:null}}`, wr.field), http.StatusBadGateway)
	}
	for _, wr := range noteWrites(t)[:2] {
		sendNoteWrite(t, wr, fmt.Sprintf(`{"data":{%q:"Done"}}`, wr.field), http.StatusBadGateway)
	}
}

// TestNoteDeletesAnswerDone checks both deletes succeed on the result "Done",
// and a rating delete fails on any other value: the web client takes only
// "Done" as a deleted rating.
func TestNoteDeletesAnswerDone(t *testing.T) {
	for _, wr := range noteWrites(t)[2:] {
		sendNoteWrite(t, wr, fmt.Sprintf(`{"data":{%q:"Done"}}`, wr.field), http.StatusOK)
	}
	rating := noteWrites(t)[3]
	sendNoteWrite(t, rating, `{"data":{"birdwatchnote_rating_delete":"Failed"}}`, http.StatusBadGateway)
}

// TestNoteDeletesAnswerUnknownIDWith404 checks a delete x.com answers with error
// 34 and no data is a 404 that leaves the account alone.
func TestNoteDeletesAnswerUnknownIDWith404(t *testing.T) {
	for _, wr := range noteWrites(t)[2:] {
		sendNoteWrite(t, wr, `{"data":{},"errors":[{"code":34,"message":"_Missing: Sorry that page does not exist"}]}`, http.StatusNotFound)
		sendNoteWrite(t, wr, `{"data":{},"errors":[{"code":144,"message":"No status found with that ID."}]}`, http.StatusNotFound)
	}
}

// TestNoteWritesRefuseReadOnlyKey checks a key without write permission gets
// 403 on every note write, with a valid body and id, before any x.com call.
func TestNoteWritesRefuseReadOnlyKey(t *testing.T) {
	for _, wr := range noteWrites(t) {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		router := chi.NewRouter()
		for _, rt := range s.v1Routes() {
			router.Method(rt.Method, rt.Path, rt.Handler)
		}
		req, ri := withReqInfo(httptest.NewRequest(wr.method, wr.url, strings.NewReader(wr.body)))
		ri.apiKey = &store.APIKey{CanWrite: false}
		req.Header.Set("X-Account", "alice")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "not allowed to write") || len(rec.ops) != 0 {
			t.Errorf("%s %s: status %d ops %v body %s, want 403 not allowed to write and no x.com call", wr.method, wr.url, w.Code, rec.ops, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}

// TestNoteWriteBodiesRefused checks a body the form would not send is a 400
// before any x.com call.
func TestNoteWriteBodiesRefused(t *testing.T) {
	notes := []string{
		`{`,
		`{"tweet_id":"12","classification":"Misleading","tags":["FactualError"],"text":"x"}`,
		`{"tweet_id":"12","classification":"NotMisleading","tags":["FactualError"],"text":"x"}`,
		`{"tweet_id":"12","classification":"NotMisleading","tags":[],"text":"x"}`,
		`{"tweet_id":"12","classification":"NotMisleading","tags":["PersonalOpinion"],"text":"  "}`,
		`{"tweet_id":"abc","classification":"NotMisleading","tags":["PersonalOpinion"],"text":"x"}`,
		`{"classification":"NotMisleading","tags":["PersonalOpinion"],"text":"x"}`,
		noteBody(t, strings.Repeat("a", 281)),
		noteBody(t, strings.Repeat("é", 281)),
	}
	for _, body := range notes {
		expectBodyRefused(t, "/v1/community-notes", body)
	}
	ratings := []string{
		`{"tweet_id":"12","helpfulness":"Great"}`,
		`{"tweet_id":"12","helpfulness":"Helpful","helpful_tags":["Rude"]}`,
		`{"tweet_id":"12","helpfulness":"NotHelpful","not_helpful_tags":["Clear"]}`,
		`{"tweet_id":"9223372036854775808","helpfulness":"Helpful"}`,
		`{"helpfulness":"Helpful"}`,
	}
	for _, body := range ratings {
		expectBodyRefused(t, "/v1/community-notes/40/rating", body)
	}
}

// expectBodyRefused sends body to url and checks the 400 came before x.com.
func expectBodyRefused(t *testing.T, url, body string) {
	t.Helper()
	rec := &opRecorder{t: t}
	s := writeIDServer(t, rec)
	expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, url, body), url+" "+body)
	assertNoLocks(t, s, url)
}

// TestNoteTextLimitCountsAsTheForm checks texts the form takes at 280
// characters reach x.com: plain text at the limit, a long link that counts as
// one, and a decomposed accent that NFC folds into one character.
func TestNoteTextLimitCountsAsTheForm(t *testing.T) {
	texts := map[string]string{
		"280 characters":    strings.Repeat("a", 280),
		"long link":         strings.Repeat("a", 270) + " https://example.com/" + strings.Repeat("p", 100),
		"bare domain":       strings.Repeat("a", 270) + " example.com/" + strings.Repeat("p", 100),
		"decomposed accent": strings.Repeat("é", 280),
	}
	for name, text := range texts {
		rec := &opRecorder{t: t, body: `{"data":{"birdwatchnote_create_v2":{"rest_id":"77"}}}`}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, http.MethodPost, "/v1/community-notes", noteBody(t, text))
		if w.Code != http.StatusCreated || len(rec.ops) != 1 {
			t.Errorf("%s: status %d ops %v body %s, want 201 and one x.com call", name, w.Code, rec.ops, w.Body.String())
		}
	}
}
