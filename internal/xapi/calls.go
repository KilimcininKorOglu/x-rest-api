package xapi

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// CalendarEvent is one event of the X Calls calendar with its occurrences in
// the read window. A repeating event lists one occurrence per repeat, all with
// the event's id.
type CalendarEvent struct {
	ID          string               `json:"id"`
	Occurrences []CalendarOccurrence `json:"occurrences"`
}

// CalendarOccurrence is one occurrence of a calendar event. Times are unix
// seconds. OccurrenceStart is the occurrence's slot in the series: a write to
// one occurrence names it by this value, and it stays the same when the
// occurrence is moved (Start then holds the new time). Another user's calendar
// (UserCalendarEvents) carries only the times, all_day, status and kind.
type CalendarOccurrence struct {
	OccurrenceStart int64               `json:"occurrence_start"`
	Start           int64               `json:"start"`
	DurationMinutes int                 `json:"duration_minutes"`
	AllDay          bool                `json:"all_day"`
	Status          string              `json:"status"` // ACTIVE or CANCELLED
	Kind            string              `json:"kind"`   // x.com's event type, such as CallingEvent or HolidayEvent
	Title           string              `json:"title,omitempty"`
	Description     string              `json:"description,omitempty"`
	TimeZone        string              `json:"tz,omitempty"`
	RRule           string              `json:"rrule,omitempty"` // RFC 5545 rule without the RRULE: prefix
	MeetingURL      string              `json:"meeting_url,omitempty"`
	ReminderMinutes *int                `json:"reminder_minutes,omitempty"` // the account's reminder, minutes before the start
	Color           string              `json:"color,omitempty"`            // the account's own color for the event
	Hidden          bool                `json:"hidden,omitempty"`           // the account hid the event
	Organizer       *CallUser           `json:"organizer,omitempty"`
	Attendees       []CallAttendee      `json:"attendees,omitempty"`
	EmailGuests     []CallEmailGuest    `json:"email_guests,omitempty"`
	Rooms           []CallRoom          `json:"rooms,omitempty"`
	External        *ExternalEventLinks `json:"external,omitempty"`
}

// CallUser is an X account as the X Calls ops return it.
type CallUser struct {
	RestID          string `json:"rest_id"`
	ScreenName      string `json:"screen_name"`
	Name            string `json:"name"`
	ProfileImageURL string `json:"profile_image_url,omitempty"`
	Blue            bool   `json:"blue,omitempty"`
	VerifiedType    string `json:"verified_type,omitempty"`
}

// CallAttendee is an invited X account and its answer (x.com sends
// NEEDS_ACTION, ACCEPTED, DECLINED or TENTATIVE).
type CallAttendee struct {
	User       CallUser `json:"user"`
	RSVPStatus string   `json:"rsvp_status,omitempty"`
}

// CallEmailGuest is a guest invited by email address.
type CallEmailGuest struct {
	Address    string `json:"address"`
	RSVPStatus string `json:"rsvp_status,omitempty"`
}

// CallRoom is a meeting room booked for the event.
type CallRoom struct {
	CalendarID string `json:"calendar_id"`
	Name       string `json:"name"`
	Answer     string `json:"answer,omitempty"`
}

// ExternalEventLinks names an event that comes from a linked Google or Outlook
// calendar; provider and external_id are what an answer to it needs.
type ExternalEventLinks struct {
	Provider   string `json:"provider"`
	ExternalID string `json:"external_id"`
	HTMLLink   string `json:"html_link,omitempty"`
	JoinURI    string `json:"join_uri,omitempty"`
	Location   string `json:"location,omitempty"`
}

// CalendarLink is a Google or Outlook calendar linked to the account.
type CalendarLink struct {
	Provider     string `json:"provider"`
	AccountEmail string `json:"account_email,omitempty"`
	Status       string `json:"status"` // LINKED or REVOKED
}

// CalendarEvents reads the account's X Calls calendar between from and to
// (unix seconds, multiples of 60).
func (c *XClient) CalendarEvents(from, to int64) ([]CalendarEvent, error) {
	payload, err := c.call("scheduledCallsApiList", CallWindow(from, to))
	if err != nil {
		return nil, err
	}
	return parseCalendarEvents(asSlice(dig(payload, "data", "calendar_list_events", "events")))
}

// UserCalendarEvents reads the busy times another account's calendar shows
// this account between from and to.
func (c *XClient) UserCalendarEvents(userID string, from, to int64) ([]CalendarEvent, error) {
	vars := CallWindow(from, to)
	vars["restId"] = userID
	payload, err := c.call("scheduledCallsApiListUser", vars)
	if err != nil {
		return nil, err
	}
	return parseCalendarEvents(asSlice(dig(payload, "data", "user_result_by_rest_id", "result", "calendar_events", "events")))
}

// CallPeople searches the accounts the X Calls app offers to invite.
func (c *XClient) CallPeople(query string, count int) ([]CallUser, error) {
	payload, err := c.call("scheduledCallsApiSearchPeople", map[string]any{"query": query, "count": count})
	if err != nil {
		return nil, err
	}
	people := []CallUser{}
	for _, it := range asSlice(dig(payload, "data", "search_by_raw_query", "x_chat_users_typeahead")) {
		if u := parseCallUser(asMap(dig(asMap(it), "typeahead_user", "user_results", "result"))); u != nil {
			people = append(people, *u)
		}
	}
	return people, nil
}

// CalendarLinks lists the Google and Outlook calendars linked to the account.
func (c *XClient) CalendarLinks() ([]CalendarLink, error) {
	payload, err := c.call("externalCalendarLinksList", map[string]any{})
	if err != nil {
		return nil, err
	}
	links := []CalendarLink{}
	for _, it := range asSlice(dig(payload, "data", "calendar_external_links")) {
		m := asMap(it)
		links = append(links, CalendarLink{
			Provider:     asString(m["provider"]),
			AccountEmail: asString(m["account_email"]),
			Status:       asString(m["status"]),
		})
	}
	return links, nil
}

// CallWindow gives the fromMin and toMin variables for a window in unix
// seconds. x.com reads them only as strings of minutes: numbers give an empty
// list without an error (measured).
func CallWindow(from, to int64) map[string]any {
	return map[string]any{"fromMin": unixMinutes(from), "toMin": unixMinutes(to)}
}

// unixMinutes turns unix seconds into the string of minutes x.com reads.
func unixMinutes(sec int64) string {
	return strconv.FormatInt(sec/60, 10)
}

// parseCalendarEvents parses a list of event nodes. A time x.com sends that is
// not a number of minutes is an error, never a zero time.
func parseCalendarEvents(nodes []any) ([]CalendarEvent, error) {
	events := []CalendarEvent{}
	for _, n := range nodes {
		m := asMap(n)
		ev := CalendarEvent{ID: asString(m["rest_id"]), Occurrences: []CalendarOccurrence{}}
		for _, o := range asSlice(m["occurrences"]) {
			occ, err := parseOccurrence(asMap(o))
			if err != nil {
				return nil, fmt.Errorf("calendar event %s: %w", ev.ID, err)
			}
			ev.Occurrences = append(ev.Occurrences, occ)
		}
		events = append(events, ev)
	}
	return events, nil
}

// parseOccurrence parses one occurrence node.
func parseOccurrence(o map[string]any) (CalendarOccurrence, error) {
	slot, err := minutesToUnix(o["occurrence_start_min"])
	if err != nil {
		return CalendarOccurrence{}, fmt.Errorf("occurrence_start_min: %w", err)
	}
	start, err := minutesToUnix(o["start_min"])
	if err != nil {
		return CalendarOccurrence{}, fmt.Errorf("start_min: %w", err)
	}
	meta, err := parseViewerMetadata(o["viewer_metadata"])
	if err != nil {
		return CalendarOccurrence{}, err
	}
	kind := asMap(o["kind"])
	return CalendarOccurrence{
		OccurrenceStart: slot,
		Start:           start,
		DurationMinutes: asInt(o["duration_min"]),
		AllDay:          asBool(o["all_day"]),
		Status:          asString(o["status"]),
		Kind:            asString(kind["__typename"]),
		Title:           asString(o["title"]),
		Description:     asString(o["description"]),
		TimeZone:        asString(o["tz"]),
		RRule:           asString(o["rrule"]),
		MeetingURL:      asString(kind["meeting_url"]),
		ReminderMinutes: optInt(o["viewer_notify_before_min"]),
		Color:           meta.Color,
		Hidden:          meta.Hidden,
		Organizer:       parseCallUser(asMap(dig(o, "organizer", "result"))),
		Attendees:       parseAttendees(asSlice(o["attendees"])),
		EmailGuests:     parseEmailGuests(asSlice(o["email_guests"])),
		Rooms:           parseRooms(asSlice(o["rooms"])),
		External:        parseExternalLinks(kind),
	}, nil
}

// minutesToUnix reads x.com's string of epoch minutes as unix seconds.
func minutesToUnix(v any) (int64, error) {
	s, ok := v.(string)
	if !ok {
		return 0, fmt.Errorf("want a string of minutes, got %T", v)
	}
	m, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	return m * 60, nil
}

// optInt returns a JSON number as an int, or nil when x.com sent none.
func optInt(v any) *int {
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	n := int(f)
	return &n
}

// callMetadata is the account's own settings on an event: x.com keeps them as
// a JSON string in viewer_metadata.
type callMetadata struct {
	Color  string `json:"color"`
	Hidden bool   `json:"hidden"`
}

// parseViewerMetadata decodes viewer_metadata; a missing or null value means
// no settings.
func parseViewerMetadata(v any) (callMetadata, error) {
	var meta callMetadata
	s, ok := v.(string)
	if !ok || s == "" {
		return meta, nil
	}
	if err := json.Unmarshal([]byte(s), &meta); err != nil {
		return meta, fmt.Errorf("viewer_metadata: %w", err)
	}
	return meta, nil
}

// parseCallUser reads a user_results.result node, or nil without one.
func parseCallUser(u map[string]any) *CallUser {
	if asString(u["rest_id"]) == "" {
		return nil
	}
	return &CallUser{
		RestID:          asString(u["rest_id"]),
		ScreenName:      asString(dig(u, "core", "screen_name")),
		Name:            asString(dig(u, "core", "name")),
		ProfileImageURL: asString(dig(u, "avatar", "image_url")),
		Blue:            asBool(dig(u, "verification", "is_blue_verified")),
		VerifiedType:    asString(dig(u, "verification", "verified_type")),
	}
}

func parseAttendees(nodes []any) []CallAttendee {
	var out []CallAttendee
	for _, n := range nodes {
		m := asMap(n)
		if u := parseCallUser(asMap(dig(m, "user_results", "result"))); u != nil {
			out = append(out, CallAttendee{User: *u, RSVPStatus: asString(m["rsvp_status"])})
		}
	}
	return out
}

func parseEmailGuests(nodes []any) []CallEmailGuest {
	var out []CallEmailGuest
	for _, n := range nodes {
		m := asMap(n)
		out = append(out, CallEmailGuest{Address: asString(m["address"]), RSVPStatus: asString(m["rsvp_status"])})
	}
	return out
}

func parseRooms(nodes []any) []CallRoom {
	var out []CallRoom
	for _, n := range nodes {
		m := asMap(n)
		out = append(out, CallRoom{CalendarID: asString(m["calendar_id"]), Name: asString(m["name"]), Answer: asString(m["answer"])})
	}
	return out
}

// parseExternalLinks reads the linked-calendar fields of an event kind, or nil
// for an event that is not from a linked calendar.
func parseExternalLinks(kind map[string]any) *ExternalEventLinks {
	id := asString(kind["external_id"])
	if id == "" {
		return nil
	}
	return &ExternalEventLinks{
		Provider:   asString(kind["provider"]),
		ExternalID: id,
		HTMLLink:   asString(kind["html_link"]),
		JoinURI:    asString(kind["join_uri"]),
		Location:   asString(kind["location"]),
	}
}
