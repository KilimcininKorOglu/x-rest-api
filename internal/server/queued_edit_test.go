package server

import (
	"net/http"
	"testing"
	"time"
)

// futureAt is a send time far in the future (2100-01-01 UTC, unix seconds).
const futureAt = 4102444800

// queuedEdits are the two edit routes with a body x.com accepts and the op and
// "Done" reply each one needs.
var queuedEdits = []struct {
	url, body, op, reply, idKey string
}{
	{"/v1/me/drafts/40", `{"text":"new text"}`, "EditDraftTweet", `{"data":{"drafttweet_put":"Done"}}`, "draft_tweet_id"},
	{"/v1/me/scheduled-tweets/40", `{"text":"new text","execute_at":4102444800}`, "EditScheduledTweet", `{"data":{"scheduledtweet_put":"Done"}}`, "scheduled_tweet_id"},
}

// TestQueuedEditsReachXcom checks a valid edit calls its op once with the id
// from the path and the new text, and answers 200.
func TestQueuedEditsReachXcom(t *testing.T) {
	for _, e := range queuedEdits {
		rec := &opRecorder{t: t, body: e.reply}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, http.MethodPatch, e.url, e.body)
		if w.Code != http.StatusOK || len(rec.ops) != 1 || rec.ops[0] != e.op {
			t.Fatalf("%s: status %d ops %v body %s; want 200 and one %s", e.url, w.Code, rec.ops, w.Body.String(), e.op)
		}
		vars := rec.vars[0]
		req, ok := vars["post_tweet_request"].(map[string]any)
		if vars[e.idKey] != "40" || !ok || req["status"] != "new text" {
			t.Errorf("%s: variables %v; want %s 40 and status \"new text\"", e.url, vars, e.idKey)
		}
		assertAccountUntouched(t, s)
	}
	rec := &opRecorder{t: t, body: queuedEdits[1].reply}
	if sendWrite(t, writeIDServer(t, rec), http.MethodPatch, queuedEdits[1].url, queuedEdits[1].body); rec.vars[0]["execute_at"] != float64(futureAt) {
		t.Errorf("scheduled edit execute_at %v; want %d", rec.vars[0]["execute_at"], futureAt)
	}
}

// TestQueuedEditsRefuseBadBodies checks a body x.com would refuse (blank text
// is error 170, a missing or past send time is error 273) or that is not JSON
// gets 400 before any account is used.
func TestQueuedEditsRefuseBadBodies(t *testing.T) {
	bad := map[string][]string{
		"/v1/me/drafts/40": {`{`, `{}`, `{"text":""}`, `{"text":" \t\n"}`},
		"/v1/me/scheduled-tweets/40": {`{`, `{"execute_at":4102444800}`, `{"text":"  ","execute_at":4102444800}`,
			`{"text":"x"}`, `{"text":"x","execute_at":0}`, `{"text":"x","execute_at":1000}`, `{"text":"x","execute_at":-5}`},
	}
	for url, bodies := range bad {
		for _, body := range bodies {
			rec := &opRecorder{t: t, body: `{"data":{}}`}
			s := writeIDServer(t, rec)
			expectRefused(t, s, rec, sendWrite(t, s, http.MethodPatch, url, body), url+" "+body)
		}
	}
}

// TestQueuedEditsCheckBodyBeforeKey checks the body is refused with 400 even
// for a key that may not write, and that a valid body from such a key gets 403
// without a call to x.com.
func TestQueuedEditsCheckBodyBeforeKey(t *testing.T) {
	for _, e := range queuedEdits {
		rec := &opRecorder{t: t, body: e.reply}
		s := writeIDServer(t, rec)
		if w := sendReadOnlyMethod(s, http.MethodPatch, e.url, `{"text":" "}`); w.Code != http.StatusBadRequest {
			t.Errorf("%s blank text with a read-only key: status %d; want 400", e.url, w.Code)
		}
		if w := sendReadOnlyMethod(s, http.MethodPatch, e.url, e.body); w.Code != http.StatusForbidden {
			t.Errorf("%s with a read-only key: status %d; want 403", e.url, w.Code)
		}
		if len(rec.ops) != 0 {
			t.Errorf("%s: ops %v; want no x.com call", e.url, rec.ops)
		}
		assertAccountUntouched(t, s)
	}
}

// TestScheduleTweetChecksItsBody checks POST /v1/me/scheduled-tweets refuses blank text
// (x.com error 170) and a send time that is not in the future (error 273) with
// 400 before any account is used, and that a valid body reaches x.com once.
func TestScheduleTweetChecksItsBody(t *testing.T) {
	for _, body := range []string{`{"text":"  ","execute_at":4102444800}`, `{"text":"x","execute_at":1000}`, `{"text":"x","execute_at":-5}`, `{"text":"x"}`} {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, "/v1/me/scheduled-tweets", body), "POST /v1/me/scheduled-tweets "+body)
	}
	rec := &opRecorder{t: t, body: `{"data":{"tweet":{"rest_id":"40"}}}`}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/me/scheduled-tweets", `{"text":"later","execute_at":4102444800}`)
	if w.Code != http.StatusCreated || len(rec.ops) != 1 || rec.ops[0] != "CreateScheduledTweet" {
		t.Errorf("valid schedule: status %d ops %v; want 201 and one CreateScheduledTweet", w.Code, rec.ops)
	}
	assertAccountUntouched(t, s)
}

// TestCheckScheduleNeedsAFutureTime checks the boundary of the send time
// rule: now itself is refused, one second later is accepted.
func TestCheckScheduleNeedsAFutureTime(t *testing.T) {
	now := time.Unix(1800000000, 0)
	if err := checkSchedule(scheduleTweetBody{Text: "x", ExecuteAt: 1800000000}, now); err == nil {
		t.Error("execute_at equal to now accepted; want an error")
	}
	if err := checkSchedule(scheduleTweetBody{Text: "x", ExecuteAt: 1800000001}, now); err != nil {
		t.Errorf("execute_at one second after now: %v; want no error", err)
	}
}
