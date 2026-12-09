package xapi

import (
	"encoding/json"
	"errors"
	"io"
	"path"
	"reflect"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// postRecorder answers each GraphQL call with the reply for its op and records
// the op names and the variables of the request body.
type postRecorder struct {
	tls_client.HttpClient
	t       *testing.T
	replies map[string]string
	ops     []string
	vars    []map[string]any
}

func (p *postRecorder) Do(req *http.Request) (*http.Response, error) {
	op := path.Base(req.URL.Path)
	vars := map[string]any{}
	if raw := req.URL.Query().Get("variables"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &vars); err != nil {
			p.t.Fatalf("variables of %s: %v", op, err)
		}
	} else {
		var envelope struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(req.Body).Decode(&envelope); err != nil {
			p.t.Fatalf("body of %s: %v", op, err)
		}
		vars = envelope.Variables
	}
	p.ops = append(p.ops, op)
	p.vars = append(p.vars, vars)
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(p.replies[op]))}, nil
}

// Replies x.com gives a successful call write (shapes from live runs).
var callWriteReplies = map[string]string{
	"scheduledCallsApiSchedule":         `{"data":{"calendar_schedule_event":{"event":{"id":"Q2FsZW5kYXJFdmVudDo3","rest_id":"7","occurrences":[{"kind":{"__typename":"CallingEvent","meeting_url":"https://x.com/i/call/abc-def-ghi"}}]}}}}`,
	"scheduledCallsApiUpdate":           `{"data":{"calendar_update_event":{"event":{"rest_id":"7","occurrences":[{}]}}}}`,
	"scheduledCallsApiRsvp":             `{"data":{"calendar_rsvp_event":{"event":{"rest_id":"7","occurrences":[{}]}}}}`,
	"scheduledCallsApiSetEventReminder": `{"data":{"calendar_set_event_reminder":{"event":{"rest_id":"7","occurrences":[{"viewer_notify_before_min":15}]}}}}`,
	"scheduledCallsApiSetEventMetadata": `{"data":{"calendar_set_event_metadata":{"event":{"rest_id":"7","occurrences":[{"viewer_metadata":null}]}}}}`,
	"scheduledCallsApiCancel":           `{"data":{"calendar_cancel_event":{"success":true}}}`,
	"scheduledCallsApiRespondExternal":  `{"data":{"calendar_respond_external_event":{"success":true}}}`,
	"scheduledCallsApiRefreshExternal":  `{"data":{"calendar_refresh_external":[]}}`,
	"externalCalendarLinksUnlink":       `{"data":{"calendar_unlink_external":{"success":true}}}`,
	"Viewer":                            `{"data":{"viewer":{"user_results":{"result":{"__typename":"User","rest_id":"42","core":{"screen_name":"alice"}}}}}}`,
}

func newCallClient(t *testing.T, replies map[string]string) (*postRecorder, *XClient) {
	rec := &postRecorder{t: t, replies: replies}
	return rec, NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
}

// checkVars compares the variables of the last request with want, given as
// JSON, so a key that should be absent or null is checked too.
func checkVars(t *testing.T, label string, rec *postRecorder, op, want string) {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want: %v", label, err)
	}
	if len(rec.ops) == 0 || rec.ops[len(rec.ops)-1] != op {
		t.Fatalf("%s: ops %v, want the last to be %s", label, rec.ops, op)
	}
	if got := rec.vars[len(rec.vars)-1]; !reflect.DeepEqual(got, w) {
		gb, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("%s: variables\n got %s\nwant %s", label, gb, want)
	}
}

const (
	slot  = int64(1796940000) // minute 29949000
	moved = int64(1796943600) // minute 29949060
)

// TestScheduleCallSendsTheAppShape checks the create variables match what the
// X Calls app sends: title and description null when empty, attendee ids null
// when none, guest_emails and rooms left out when empty and sent as plain
// lists otherwise, the window from the start for the duration (60 by default),
// and the event id and meeting link read back.
func TestScheduleCallSendsTheAppShape(t *testing.T) {
	cases := []struct {
		label string
		in    NewCall
		want  string
	}{
		{"bare", NewCall{Start: slot, TimeZone: "UTC", Title: "Standup", RRule: "FREQ=DAILY;COUNT=3"},
			`{"event":{"start_min":"29949000","duration_min":60,"title":"Standup","description":null,"tz":"UTC","attendee_user_ids":null,"rrule":"FREQ=DAILY;COUNT=3","kind":{"calling":{}}},"emailGuests":null,"fromMin":"29949000","toMin":"29949060"}`},
		{"invitees", NewCall{Start: slot, DurationMinutes: 30, TimeZone: "Europe/Istanbul", Description: "notes",
			AttendeeIDs: []string{"12"}, GuestEmails: []string{"carol@example.com"},
			Rooms: []CallRoomRef{{CalendarID: "room1@example.com", Name: "Room 1"}}, NotifyByEmail: new(true)},
			`{"event":{"start_min":"29949000","duration_min":30,"title":null,"description":"notes","tz":"Europe/Istanbul","attendee_user_ids":["12"],"guest_emails":["carol@example.com"],"rooms":[{"calendar_id":"room1@example.com","name":"Room 1"}],"kind":{"calling":{}}},"emailGuests":true,"fromMin":"29949000","toMin":"29949030"}`},
	}
	for _, tc := range cases {
		rec, c := newCallClient(t, callWriteReplies)
		got, err := c.ScheduleCall(tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.label, err)
		}
		checkVars(t, tc.label, rec, "scheduledCallsApiSchedule", tc.want)
		if got != (ScheduledCall{ID: "7", MeetingURL: "https://x.com/i/call/abc-def-ghi"}) {
			t.Errorf("%s: result %+v", tc.label, got)
		}
	}
}

// TestUpdateCallSendsTheAppShape checks the update variables: only the fields
// set go into event, start goes with tz, invitee lists take the wrapped update
// shapes, an empty rrule is sent to stop a repeat, and the window runs from the
// new start, else the occurrence slot, for the duration (60 by default), or is
// null with neither.
func TestUpdateCallSendsTheAppShape(t *testing.T) {
	cases := []struct {
		label  string
		target CallTarget
		patch  CallPatch
		want   string
	}{
		{"title for all", CallTarget{EventID: "7", Scope: CallScopeAll}, CallPatch{Title: new("New")},
			`{"eventId":"7","occurrenceStartMin":null,"scope":"ALL","event":{"title":"New"},"emailGuests":null,"fromMin":null,"toMin":null}`},
		{"move one", CallTarget{EventID: "7", OccurrenceStart: new(slot), Scope: CallScopeThis},
			CallPatch{Start: new(moved), TimeZone: "UTC", DurationMinutes: new(30), NotifyByEmail: new(false)},
			`{"eventId":"7","occurrenceStartMin":"29949000","scope":"THIS","event":{"start_min":"29949060","tz":"UTC","duration_min":30},"emailGuests":false,"fromMin":"29949060","toMin":"29949090"}`},
		{"clear lists", CallTarget{EventID: "7", OccurrenceStart: new(slot), Scope: CallScopeThisAndFollowing},
			CallPatch{RRule: new(""), Description: new(""), GuestEmails: []string{}, Rooms: []CallRoomRef{}},
			`{"eventId":"7","occurrenceStartMin":"29949000","scope":"THIS_AND_FOLLOWING","event":{"rrule":"","description":"","guest_emails":{"addresses":[]},"rooms":{"rooms":[]}},"emailGuests":null,"fromMin":"29949000","toMin":"29949060"}`},
		{"invitees", CallTarget{EventID: "7", Scope: CallScopeAll},
			CallPatch{AttendeeIDs: []string{"12"}, GuestEmails: []string{"carol@example.com"}, Rooms: []CallRoomRef{{CalendarID: "c1", Name: "Room 1"}}},
			`{"eventId":"7","occurrenceStartMin":null,"scope":"ALL","event":{"attendee_user_ids":["12"],"guest_emails":{"addresses":["carol@example.com"]},"rooms":{"rooms":[{"calendar_id":"c1","name":"Room 1"}]}},"emailGuests":null,"fromMin":null,"toMin":null}`},
	}
	for _, tc := range cases {
		rec, c := newCallClient(t, callWriteReplies)
		if err := c.UpdateCall(tc.target, tc.patch); err != nil {
			t.Fatalf("%s: %v", tc.label, err)
		}
		if len(rec.ops) != 1 {
			t.Errorf("%s: ops %v, want one update", tc.label, rec.ops)
		}
		checkVars(t, tc.label, rec, "scheduledCallsApiUpdate", tc.want)
	}
}

// TestUpdateCallSendsTheAccountForNoAttendees checks an empty attendee list is
// sent as the account's own id, as the X Calls app does, read from Viewer.
func TestUpdateCallSendsTheAccountForNoAttendees(t *testing.T) {
	rec, c := newCallClient(t, callWriteReplies)
	if err := c.UpdateCall(CallTarget{EventID: "7", Scope: CallScopeAll}, CallPatch{AttendeeIDs: []string{}}); err != nil {
		t.Fatalf("UpdateCall: %v", err)
	}
	if !reflect.DeepEqual(rec.ops, []string{"Viewer", "scheduledCallsApiUpdate"}) {
		t.Fatalf("ops %v, want Viewer then the update", rec.ops)
	}
	checkVars(t, "no attendees", rec, "scheduledCallsApiUpdate",
		`{"eventId":"7","occurrenceStartMin":null,"scope":"ALL","event":{"attendee_user_ids":["42"]},"emailGuests":null,"fromMin":null,"toMin":null}`)
}

// TestCallWritesSendTheAppShape checks the variables of the writes that act
// on a target or a linked calendar, as the X Calls app sends them.
func TestCallWritesSendTheAppShape(t *testing.T) {
	one := CallTarget{EventID: "7", OccurrenceStart: new(slot), Scope: CallScopeThis}
	all := CallTarget{EventID: "7", Scope: CallScopeAll}
	cases := []struct {
		op, want string
		act      func(*XClient) error
	}{
		{"scheduledCallsApiCancel", `{"eventId":"7","occurrenceStartMin":null,"scope":"ALL","emailGuests":false}`,
			func(c *XClient) error { return c.CancelCall(all, new(false)) }},
		{"scheduledCallsApiRsvp", `{"eventId":"7","occurrenceStartMin":"29949000","scope":"THIS","status":"DECLINED","fromMin":"29949000","toMin":"29949060"}`,
			func(c *XClient) error { return c.RSVPCall(one, "DECLINED") }},
		{"scheduledCallsApiSetEventReminder", `{"eventId":"7","occurrenceStartMin":null,"scope":"ALL","notifyBeforeMin":15,"fromMin":null,"toMin":null}`,
			func(c *XClient) error { return c.SetCallReminder(all, 15) }},
		{"scheduledCallsApiSetEventMetadata", `{"eventId":"7","occurrenceStartMin":"29949000","scope":"THIS","metadata":"{\"color\":\"BLUE\",\"hidden\":true}","fromMin":"29949000","toMin":"29949060"}`,
			func(c *XClient) error { return c.SetCallMetadata(one, "BLUE", true) }},
		{"scheduledCallsApiSetEventMetadata", `{"eventId":"7","occurrenceStartMin":"29949000","scope":"THIS","metadata":null,"fromMin":"29949000","toMin":"29949060"}`,
			func(c *XClient) error { return c.SetCallMetadata(one, "", false) }},
		{"scheduledCallsApiRespondExternal", `{"provider":"OUTLOOK","externalId":"AAMk/x+y=","status":"TENTATIVE","allOccurrences":true}`,
			func(c *XClient) error { return c.RespondExternalCall("OUTLOOK", "AAMk/x+y=", "TENTATIVE", true) }},
		{"scheduledCallsApiRefreshExternal", `{"fromMin":null,"toMin":null}`, (*XClient).RefreshCalendars},
		{"externalCalendarLinksUnlink", `{"provider":"GOOGLE"}`, func(c *XClient) error { return c.UnlinkCalendar("GOOGLE") }},
	}
	for _, tc := range cases {
		rec, c := newCallClient(t, callWriteReplies)
		if err := tc.act(c); err != nil {
			t.Fatalf("%s: %v", tc.op, err)
		}
		checkVars(t, tc.op, rec, tc.op, tc.want)
	}
}

// TestCallWritesFailWithoutTheirResult checks a write reply that lacks the
// event, a true success flag or the occurrence list is an error, never a
// success the caller would trust.
func TestCallWritesFailWithoutTheirResult(t *testing.T) {
	all := CallTarget{EventID: "7", Scope: CallScopeAll}
	cases := []struct {
		op, reply string
		act       func(*XClient) error
	}{
		{"scheduledCallsApiSchedule", `{"data":{"calendar_schedule_event":{"event":{"occurrences":[]}}}}`,
			func(c *XClient) error { _, err := c.ScheduleCall(NewCall{Start: slot, TimeZone: "UTC"}); return err }},
		{"scheduledCallsApiUpdate", `{"data":{"calendar_update_event":{"event":{}}}}`,
			func(c *XClient) error { return c.UpdateCall(all, CallPatch{Title: new("x")}) }},
		{"scheduledCallsApiCancel", `{"data":{"calendar_cancel_event":{"success":false}}}`,
			func(c *XClient) error { return c.CancelCall(all, nil) }},
		{"externalCalendarLinksUnlink", `{"data":{"calendar_unlink_external":{}}}`,
			func(c *XClient) error { return c.UnlinkCalendar("GOOGLE") }},
		{"scheduledCallsApiRefreshExternal", `{"data":{"calendar_refresh_external":null}}`, (*XClient).RefreshCalendars},
	}
	for _, tc := range cases {
		_, c := newCallClient(t, map[string]string{tc.op: tc.reply})
		if err := tc.act(c); err == nil {
			t.Errorf("%s: reply %s gave no error", tc.op, tc.reply)
		}
	}
}

// TestCallWritesRefuseBadValues checks a reminder outside 0..10080 and a color
// the X Calls app does not offer are ErrBadInput with no request: a stored
// color must stay readable by every calendar read.
func TestCallWritesRefuseBadValues(t *testing.T) {
	all := CallTarget{EventID: "7", Scope: CallScopeAll}
	acts := map[string]func(*XClient) error{
		"reminder -1":    func(c *XClient) error { return c.SetCallReminder(all, -1) },
		"reminder 10081": func(c *XClient) error { return c.SetCallReminder(all, 10081) },
		"color pink":     func(c *XClient) error { return c.SetCallMetadata(all, "PINK", false) },
		"color blue":     func(c *XClient) error { return c.SetCallMetadata(all, "blue", false) },
	}
	for label, act := range acts {
		rec, c := newCallClient(t, callWriteReplies)
		if err := act(c); !errors.Is(err, ErrBadInput) || len(rec.ops) != 0 {
			t.Errorf("%s: err %v after %d requests; want ErrBadInput and none", label, err, len(rec.ops))
		}
	}
}
