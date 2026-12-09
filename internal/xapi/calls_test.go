package xapi

import (
	"encoding/json"
	"testing"
)

// movedOccurrence has the shape of a measured scheduledCallsApiList occurrence
// that was moved by an hour: its slot stays at the series time, start_min is
// the new time. The organizer, attendee, guest, room and linked-calendar fields
// follow the shape the X Calls app validates; every value is synthetic.
const movedOccurrence = `{"rest_id":"7","occurrences":[{
 "all_day":false,"duration_min":30,
 "kind":{"__typename":"CallingEvent","meeting_url":"https://x.com/i/call/abc-def-ghi",
  "provider":"GOOGLE","external_id":"ext-1","html_link":"https://calendar.example.com/e/1",
  "join_uri":"https://meet.example.com/xyz","location":"Room 1"},
 "occurrence_start_min":"29950440","start_min":"29950500",
 "rrule":"FREQ=DAILY;COUNT=3","status":"ACTIVE","title":"Standup","description":"Daily",
 "tz":"UTC","viewer_notify_before_min":20,
 "viewer_metadata":"{\"color\":\"blue\",\"hidden\":true}",
 "organizer":{"result":{"rest_id":"12","core":{"screen_name":"alice","name":"Alice"},
  "avatar":{"image_url":"https://pbs.example.com/a.jpg"},
  "verification":{"is_blue_verified":true,"verified_type":"Business"}}},
 "attendees":[{"rsvp_status":"ACCEPTED","user_results":{"result":{"rest_id":"13","core":{"screen_name":"bob","name":"Bob"}}}}],
 "email_guests":[{"address":"carol@example.com","rsvp_status":"TENTATIVE"}],
 "rooms":[{"calendar_id":"room-1","name":"Room 1","answer":"ACCEPTED"}]
}]}`

// parseOne parses a single event node and returns it with its only occurrence.
func parseOne(t *testing.T, body string) (CalendarEvent, CalendarOccurrence) {
	t.Helper()
	var node any
	if err := json.Unmarshal([]byte(body), &node); err != nil {
		t.Fatal(err)
	}
	events, err := parseCalendarEvents([]any{node})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || len(events[0].Occurrences) != 1 {
		t.Fatalf("events %+v; want one event with one occurrence", events)
	}
	return events[0], events[0].Occurrences[0]
}

func TestParseCalendarEventsReadsEveryField(t *testing.T) {
	ev, o := parseOne(t, movedOccurrence)
	if o.Organizer == nil || o.External == nil || len(o.Attendees) != 1 || len(o.EmailGuests) != 1 || len(o.Rooms) != 1 || o.ReminderMinutes == nil {
		t.Fatalf("occurrence %+v misses a nested field", o)
	}
	checkFields(t, []fieldCheck{
		{"id", ev.ID, "7"},
		{"occurrence_start", o.OccurrenceStart, int64(29950440 * 60)},
		{"start", o.Start, int64(29950500 * 60)},
		{"duration", o.DurationMinutes, 30},
		{"status", o.Status, "ACTIVE"},
		{"kind", o.Kind, "CallingEvent"},
		{"title", o.Title, "Standup"},
		{"description", o.Description, "Daily"},
		{"tz", o.TimeZone, "UTC"},
		{"rrule", o.RRule, "FREQ=DAILY;COUNT=3"},
		{"meeting_url", o.MeetingURL, "https://x.com/i/call/abc-def-ghi"},
		{"reminder", *o.ReminderMinutes, 20},
		{"color", o.Color, "blue"},
		{"hidden", o.Hidden, true},
		{"organizer", *o.Organizer, CallUser{RestID: "12", ScreenName: "alice", Name: "Alice", ProfileImageURL: "https://pbs.example.com/a.jpg", Blue: true, VerifiedType: "Business"}},
		{"attendee", o.Attendees[0], CallAttendee{User: CallUser{RestID: "13", ScreenName: "bob", Name: "Bob"}, RSVPStatus: "ACCEPTED"}},
		{"email guest", o.EmailGuests[0], CallEmailGuest{Address: "carol@example.com", RSVPStatus: "TENTATIVE"}},
		{"room", o.Rooms[0], CallRoom{CalendarID: "room-1", Name: "Room 1", Answer: "ACCEPTED"}},
		{"external", *o.External, ExternalEventLinks{Provider: "GOOGLE", ExternalID: "ext-1", HTMLLink: "https://calendar.example.com/e/1", JoinURI: "https://meet.example.com/xyz", Location: "Room 1"}},
	})
}

// TestParseCalendarEventsRefusesBadTimes checks a time or metadata x.com sends
// in a form the parser cannot read is an error, never a zero time or a dropped
// setting.
func TestParseCalendarEventsRefusesBadTimes(t *testing.T) {
	cases := map[string]string{
		"slot as a number": `{"rest_id":"7","occurrences":[{"occurrence_start_min":29950440,"start_min":"29950440"}]}`,
		"start not digits": `{"rest_id":"7","occurrences":[{"occurrence_start_min":"29950440","start_min":"soon"}]}`,
		"missing start":    `{"rest_id":"7","occurrences":[{"occurrence_start_min":"29950440"}]}`,
		"bad metadata":     `{"rest_id":"7","occurrences":[{"occurrence_start_min":"1","start_min":"1","viewer_metadata":"{color"}]}`,
	}
	for name, body := range cases {
		var node any
		if err := json.Unmarshal([]byte(body), &node); err != nil {
			t.Fatal(err)
		}
		if events, err := parseCalendarEvents([]any{node}); err == nil {
			t.Errorf("%s: got %+v; want an error", name, events)
		}
	}
}

// TestParseCalendarEventsReadsAnotherUsersBusyTimes uses the measured
// scheduledCallsApiListUser shape: times, all_day, status and kind only.
func TestParseCalendarEventsReadsAnotherUsersBusyTimes(t *testing.T) {
	body := `{"id":"Q2FsZW5kYXJFdmVudDo3","rest_id":"7","occurrences":[{"all_day":false,"duration_min":30,` +
		`"kind":{"__typename":"CallingEvent"},"occurrence_start_min":"29949000","start_min":"29949000","status":"ACTIVE"}]}`
	_, o := parseOne(t, body)
	want := CalendarOccurrence{OccurrenceStart: 29949000 * 60, Start: 29949000 * 60, DurationMinutes: 30, Status: "ACTIVE", Kind: "CallingEvent"}
	got, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	exp, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(exp) {
		t.Errorf("occurrence %s; want %s", got, exp)
	}
}

// TestCallWindowSendsStringMinutes checks the window variables are strings of
// minutes: x.com answers numbers with an empty list (measured).
func TestCallWindowSendsStringMinutes(t *testing.T) {
	v := CallWindow(1796940000, 1796943600)
	if v["fromMin"] != "29949000" || v["toMin"] != "29949060" {
		t.Errorf("window %v; want fromMin \"29949000\" and toMin \"29949060\"", v)
	}
}

func TestCallPeopleParsesTypeahead(t *testing.T) {
	body := `{"data":{"search_by_raw_query":{"x_chat_users_typeahead":[` +
		`{"typeahead_user":{"user_results":{"result":{"rest_id":"12","core":{"screen_name":"alice","name":"Alice"}}}}},` +
		`{"typeahead_user":{"user_results":{"result":{"__typename":"UserUnavailable"}}}}]}}}`
	c := NewClientFor(&Session{client: &bodyClient{body: body}, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	people, err := c.CallPeople("al", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0] != (CallUser{RestID: "12", ScreenName: "alice", Name: "Alice"}) {
		t.Errorf("people %+v; want only alice", people)
	}
}
