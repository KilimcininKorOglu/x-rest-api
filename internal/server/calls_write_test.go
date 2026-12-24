package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// callWrite is one X Calls write request.
type callWriteReq struct {
	method, url, body string
}

// badCallWrites are requests the server must refuse before any account is
// used: times x.com cannot hold, a missing or unknown scope, a scope that
// needs an occurrence without one, values outside what the X Calls app sends,
// and invitees x.com could not use.
var badCallWrites = []callWriteReq{
	{http.MethodPost, "/v1/calls", `not json`},
	{http.MethodPost, "/v1/calls", `{}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940030,"tz":"UTC"}`},
	{http.MethodPost, "/v1/calls", `{"start":-60,"tz":"UTC"}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"  "}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC","duration_minutes":-5}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC","attendee_user_ids":["alice"]}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC","guest_emails":[" "]}`},
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC","rooms":[{"calendar_id":"c1"}]}`},
	{http.MethodPatch, "/v1/calls/7", `{"title":"x"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"all","title":"x"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"THIS","title":"x"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"THIS_AND_FOLLOWING","title":"x"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"THIS","occurrence_start":1796940001,"title":"x"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL"}`},
	// The X Calls app asks this question about a change and sends no request
	// without one: a mail to the guests must have something to tell.
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","notify_by_email":true}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","start":1796940000}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","start":1796940030,"tz":"UTC"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","duration_minutes":0}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","title":"x","tz":"UTC"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","title":"` + strings.Repeat("a", 64<<10) + `"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","attendee_user_ids":["12","x"]}`},
	{http.MethodPost, "/v1/calls/7/cancellations", ``},
	{http.MethodPost, "/v1/calls/7/cancellations", `{}`},
	{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"THIS"}`},
	{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"THIS","occurrence_start":1796940030}`},
	{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"ALL","occurrence_start":"abc"}`},
	{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"ALL","notify_by_email":"yes"}`},
	{http.MethodPost, "/v1/calls/7/rsvp", `{"scope":"ALL"}`},
	{http.MethodPost, "/v1/calls/7/rsvp", `{"scope":"ALL","status":"going"}`},
	{http.MethodPut, "/v1/calls/7/reminder", `{"scope":"ALL"}`},
	{http.MethodPut, "/v1/calls/7/reminder", `{"scope":"ALL","minutes":-1}`},
	{http.MethodPut, "/v1/calls/7/reminder", `{"scope":"ALL","minutes":10081}`},
	{http.MethodPut, "/v1/calls/7/metadata", `{"scope":"ALL","color":"blue"}`},
	{http.MethodPut, "/v1/calls/7/metadata", `{"scope":"ALL","color":"PINK"}`},
	{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"ICLOUD","external_id":"e1","status":"ACCEPTED"}`},
	{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"GOOGLE","external_id":" ","status":"ACCEPTED"}`},
	{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"GOOGLE","external_id":"` + strings.Repeat("a", 1025) + `","status":"ACCEPTED"}`},
	{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"GOOGLE","external_id":"e1","status":"maybe"}`},
	{http.MethodDelete, "/v1/calls/calendars/icloud", ``},
}

// TestCallWritesRefuseBadRequests checks each bad request is a 400 with no
// call to x.com and the account left as it was, with writes switched on so
// only the request check can refuse it.
func TestCallWritesRefuseBadRequests(t *testing.T) {
	for _, req := range badCallWrites {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, req.method, req.url, req.body), req.method+" "+req.url+" "+req.body)
	}
}

// goodCallWrites are valid requests, one per X Calls write route.
var goodCallWrites = []callWriteReq{
	{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC"}`},
	{http.MethodPatch, "/v1/calls/7", `{"scope":"ALL","title":"x"}`},
	{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"ALL"}`},
	{http.MethodPost, "/v1/calls/7/rsvp", `{"scope":"ALL","status":"ACCEPTED"}`},
	{http.MethodPut, "/v1/calls/7/reminder", `{"scope":"ALL","minutes":15}`},
	{http.MethodPut, "/v1/calls/7/metadata", `{"scope":"ALL","color":"BLUE"}`},
	{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"GOOGLE","external_id":"e1","status":"ACCEPTED"}`},
	{http.MethodPost, "/v1/calls/calendars/refresh", ``},
	{http.MethodDelete, "/v1/calls/calendars/google", ``},
}

// TestCallWritesNeedWritesOn checks every X Calls write is a 403 with no call
// to x.com while writes are switched off, the default, and leaves the account
// as it was.
func TestCallWritesNeedWritesOn(t *testing.T) {
	for _, req := range goodCallWrites {
		rec := &opRecorder{t: t, byOp: callWriteReplies}
		s := rawServer(t, rec)
		w := sendWrite(t, s, req.method, req.url, req.body)
		if w.Code != http.StatusForbidden || len(rec.ops) != 0 {
			t.Errorf("%s %s: status %d ops %v; want 403 and no x.com call", req.method, req.url, w.Code, rec.ops)
		}
		checkAccountUntouched(t, s)
	}
}

// Replies x.com gives a successful call write.
var callWriteReplies = map[string]string{
	"scheduledCallsApiSchedule":        `{"data":{"calendar_schedule_event":{"event":{"rest_id":"7","occurrences":[{"kind":{"__typename":"CallingEvent","meeting_url":"https://x.com/i/call/abc-def-ghi"}}]}}}}`,
	"scheduledCallsApiUpdate":          `{"data":{"calendar_update_event":{"event":{"rest_id":"7"}}}}`,
	"scheduledCallsApiCancel":          `{"data":{"calendar_cancel_event":{"success":true}}}`,
	"scheduledCallsApiRespondExternal": `{"data":{"calendar_respond_external_event":{"success":true}}}`,
	"scheduledCallsApiRefreshExternal": `{"data":{"calendar_refresh_external":[]}}`,
	"externalCalendarLinksUnlink":      `{"data":{"calendar_unlink_external":{"success":true}}}`,
}

// TestCallWritesSendTheirOps checks good requests reach x.com through their op
// with the values the caller sent: the id, the slot in minutes, an rrule ""
// that stops a repeat, an Outlook id with "/", "+" and "=", and the provider
// in x.com's case.
func TestCallWritesSendTheirOps(t *testing.T) {
	cases := []struct {
		req    callWriteReq
		status int
		op     string
		want   map[string]any
	}{
		{callWriteReq{http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC","title":"Standup"}`}, http.StatusCreated,
			"scheduledCallsApiSchedule", map[string]any{"fromMin": "29949000", "toMin": "29949060"}},
		{callWriteReq{http.MethodPatch, "/v1/calls/7", `{"scope":"THIS","occurrence_start":1796940000,"rrule":""}`}, http.StatusOK,
			"scheduledCallsApiUpdate", map[string]any{"eventId": "7", "occurrenceStartMin": "29949000", "scope": "THIS", "event": map[string]any{"rrule": ""}}},
		{callWriteReq{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"ALL","notify_by_email":false}`}, http.StatusOK,
			"scheduledCallsApiCancel", map[string]any{"eventId": "7", "occurrenceStartMin": nil, "scope": "ALL", "emailGuests": false}},
		{callWriteReq{http.MethodPost, "/v1/calls/7/cancellations", `{"scope":"THIS","occurrence_start":1796940000,"notify_by_email":true}`}, http.StatusOK,
			"scheduledCallsApiCancel", map[string]any{"eventId": "7", "occurrenceStartMin": "29949000", "scope": "THIS", "emailGuests": true}},
		{callWriteReq{http.MethodPost, "/v1/calls/external/rsvp", `{"provider":"OUTLOOK","external_id":"AAMk/x+y=","status":"DECLINED"}`}, http.StatusOK,
			"scheduledCallsApiRespondExternal", map[string]any{"provider": "OUTLOOK", "externalId": "AAMk/x+y=", "status": "DECLINED", "allOccurrences": false}},
		{callWriteReq{http.MethodPost, "/v1/calls/calendars/refresh", ``}, http.StatusOK,
			"scheduledCallsApiRefreshExternal", map[string]any{"fromMin": nil}},
		{callWriteReq{http.MethodDelete, "/v1/calls/calendars/outlook", ``}, http.StatusOK,
			"externalCalendarLinksUnlink", map[string]any{"provider": "OUTLOOK"}},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, byOp: callWriteReplies}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, tc.req.method, tc.req.url, tc.req.body)
		label := tc.req.method + " " + tc.req.url
		if w.Code != tc.status || len(rec.ops) != 1 || rec.ops[0] != tc.op {
			t.Errorf("%s: status %d ops %v body %s; want %d and %s", label, w.Code, rec.ops, w.Body.String(), tc.status, tc.op)
			continue
		}
		for k, v := range tc.want {
			if got, ok := rec.vars[0][k]; !ok || !jsonEqual(t, got, v) {
				t.Errorf("%s: %s = %v, want %v", label, k, got, v)
			}
		}
	}
}

// jsonEqual compares two decoded JSON values by their encoding.
func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	ab, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	bb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(ab) == string(bb)
}

// TestCreateCallAnswersTheEvent checks a new event is answered 201 with the id
// and meeting link x.com returned.
func TestCreateCallAnswersTheEvent(t *testing.T) {
	rec := &opRecorder{t: t, byOp: callWriteReplies}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/calls", `{"start":1796940000,"tz":"UTC"}`)
	var got struct {
		Data struct {
			ID         string `json:"id"`
			MeetingURL string `json:"meeting_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	if w.Code != http.StatusCreated || got.Data.ID != "7" || got.Data.MeetingURL != "https://x.com/i/call/abc-def-ghi" {
		t.Errorf("status %d body %s; want 201 with id 7 and the meeting link", w.Code, w.Body.String())
	}
}
