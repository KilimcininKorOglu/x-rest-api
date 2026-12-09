package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/openapi"
	"x-rest-api/internal/xapi"
)

const (
	maxExternalIDBytes = 1024     // bounds the linked-calendar event id a caller sends
	maxCallBodyBytes   = 64 << 10 // bounds an X Calls write body
)

// callCancelParams documents the query of DELETE /v1/calls/{id}.
var callCancelParams = []openapi.Param{
	{Name: "scope", In: "query", Type: "string", Required: true, Desc: "THIS, THIS_AND_FOLLOWING or ALL."},
	{Name: "occurrence_start", In: "query", Type: "integer", Desc: "The occurrence's occurrence_start from a calendar read (unix seconds); required unless scope is ALL."},
	{Name: "notify_by_email", In: "query", Type: "boolean", Desc: "true or false: whether x.com emails the guests; absent leaves the choice to x.com."},
}

// callCreateBody is the JSON body of POST /v1/calls. Times are unix seconds on
// a whole minute; tz is an IANA zone such as Europe/Istanbul.
type callCreateBody struct {
	Start           int64              `json:"start"`
	DurationMinutes int                `json:"duration_minutes"` // 0 or absent means 60
	TimeZone        string             `json:"tz"`
	Title           string             `json:"title"`
	Description     string             `json:"description"`
	RRule           string             `json:"rrule"` // RFC 5545 rule without the RRULE: prefix
	AttendeeUserIDs []string           `json:"attendee_user_ids"`
	GuestEmails     []string           `json:"guest_emails"`
	Rooms           []xapi.CallRoomRef `json:"rooms"`
	NotifyByEmail   *bool              `json:"notify_by_email"`
}

// callUpdateBody is the JSON body of PATCH /v1/calls/{id}. A field left out
// stays as it is; tz goes only with start, rrule "" stops a repeat and
// attendee_user_ids [] leaves only the account invited, as the X Calls app
// does.
type callUpdateBody struct {
	Scope           string             `json:"scope"`
	OccurrenceStart *int64             `json:"occurrence_start"`
	Start           *int64             `json:"start"`
	TimeZone        string             `json:"tz"` // required with start
	DurationMinutes *int               `json:"duration_minutes"`
	Title           *string            `json:"title"`
	Description     *string            `json:"description"`
	RRule           *string            `json:"rrule"`
	AttendeeUserIDs []string           `json:"attendee_user_ids"`
	GuestEmails     []string           `json:"guest_emails"`
	Rooms           []xapi.CallRoomRef `json:"rooms"`
	NotifyByEmail   *bool              `json:"notify_by_email"`
}

// callRSVPBody is the JSON body of POST /v1/calls/{id}/rsvp.
type callRSVPBody struct {
	Scope           string `json:"scope"`
	OccurrenceStart *int64 `json:"occurrence_start"`
	Status          string `json:"status"` // ACCEPTED, DECLINED or TENTATIVE
}

// callReminderBody is the JSON body of PUT /v1/calls/{id}/reminder.
type callReminderBody struct {
	Scope           string `json:"scope"`
	OccurrenceStart *int64 `json:"occurrence_start"`
	Minutes         *int   `json:"minutes"` // 0 to 10080 before the start
}

// callMetadataBody is the JSON body of PUT /v1/calls/{id}/metadata. Both
// values replace the account's current ones.
type callMetadataBody struct {
	Scope           string `json:"scope"`
	OccurrenceStart *int64 `json:"occurrence_start"`
	Color           string `json:"color"` // GRAY, RED, ORANGE, YELLOW, GREEN, TEAL, BLUE, PURPLE, MAGENTA or "" for none
	Hidden          bool   `json:"hidden"`
}

// externalRSVPBody is the JSON body of POST /v1/calls/external/rsvp. The id
// is in the body because Outlook event ids hold "/", "+" and "=".
type externalRSVPBody struct {
	Provider       string `json:"provider"`    // GOOGLE or OUTLOOK, as external.provider reads
	ExternalID     string `json:"external_id"` // external.external_id from a calendar read
	Status         string `json:"status"`      // ACCEPTED, DECLINED or TENTATIVE
	AllOccurrences bool   `json:"all_occurrences"`
}

// callTarget checks scope and occurrence_start. The scope is required, and
// every scope but ALL names one occurrence by its slot.
func callTarget(id, scope string, occ *int64) (xapi.CallTarget, error) {
	if !slices.Contains(xapi.CallScopes, scope) {
		return xapi.CallTarget{}, errors.New("scope must be THIS, THIS_AND_FOLLOWING or ALL")
	}
	if occ == nil && scope != xapi.CallScopeAll {
		return xapi.CallTarget{}, errors.New("occurrence_start is required unless scope is ALL")
	}
	if occ != nil && !wholeMinute(*occ) {
		return xapi.CallTarget{}, errors.New("occurrence_start must be unix seconds, a positive multiple of 60")
	}
	return xapi.CallTarget{EventID: id, OccurrenceStart: occ, Scope: scope}, nil
}

// wholeMinute reports whether unix seconds fall on a whole minute after the
// epoch, the only times x.com's minute fields can hold.
func wholeMinute(sec int64) bool { return sec > 0 && sec%60 == 0 }

// checkInvitees refuses invitee lists x.com could not use.
func checkInvitees(ids, emails []string, rooms []xapi.CallRoomRef) error {
	for _, id := range ids {
		if !validID(id) {
			return errors.New("attendee_user_ids must hold numeric user ids")
		}
	}
	for _, e := range emails {
		if strings.TrimSpace(e) == "" {
			return errors.New("guest_emails must not hold a blank address")
		}
	}
	for _, rm := range rooms {
		if rm.CalendarID == "" || rm.Name == "" {
			return errors.New("each room needs calendar_id and name")
		}
	}
	return nil
}

// request checks a create body and turns it into the xapi call.
func (b callCreateBody) request() (xapi.NewCall, error) {
	if !wholeMinute(b.Start) {
		return xapi.NewCall{}, errors.New("start must be unix seconds, a positive multiple of 60")
	}
	if b.DurationMinutes < 0 {
		return xapi.NewCall{}, errors.New("duration_minutes must be at least 1")
	}
	if strings.TrimSpace(b.TimeZone) == "" {
		return xapi.NewCall{}, errors.New("missing required field tz")
	}
	if err := checkInvitees(b.AttendeeUserIDs, b.GuestEmails, b.Rooms); err != nil {
		return xapi.NewCall{}, err
	}
	return xapi.NewCall{
		Start: b.Start, DurationMinutes: b.DurationMinutes, TimeZone: b.TimeZone,
		Title: b.Title, Description: b.Description, RRule: b.RRule,
		AttendeeIDs: b.AttendeeUserIDs, GuestEmails: b.GuestEmails, Rooms: b.Rooms,
		NotifyByEmail: b.NotifyByEmail,
	}, nil
}

// patch checks the changed fields of an update body and turns them into the
// xapi patch.
func (b callUpdateBody) patch() (xapi.CallPatch, error) {
	changes := []bool{b.Start != nil, b.DurationMinutes != nil, b.Title != nil, b.Description != nil,
		b.RRule != nil, b.AttendeeUserIDs != nil, b.GuestEmails != nil, b.Rooms != nil}
	if !slices.Contains(changes, true) {
		return xapi.CallPatch{}, errors.New("nothing to change: send start, duration_minutes, title, description, rrule or an invitee list")
	}
	if b.Start != nil && (!wholeMinute(*b.Start) || strings.TrimSpace(b.TimeZone) == "") {
		return xapi.CallPatch{}, errors.New("start must be unix seconds, a positive multiple of 60, and needs tz")
	}
	if b.Start == nil && b.TimeZone != "" {
		return xapi.CallPatch{}, errors.New("tz is taken only with start")
	}
	if b.DurationMinutes != nil && *b.DurationMinutes < 1 {
		return xapi.CallPatch{}, errors.New("duration_minutes must be at least 1")
	}
	if err := checkInvitees(b.AttendeeUserIDs, b.GuestEmails, b.Rooms); err != nil {
		return xapi.CallPatch{}, err
	}
	return xapi.CallPatch{
		Start: b.Start, TimeZone: b.TimeZone, DurationMinutes: b.DurationMinutes,
		Title: b.Title, Description: b.Description, RRule: b.RRule,
		AttendeeIDs: b.AttendeeUserIDs, GuestEmails: b.GuestEmails, Rooms: b.Rooms,
		NotifyByEmail: b.NotifyByEmail,
	}, nil
}

// readCallBody decodes a JSON body of at most maxCallBodyBytes and answers 400
// when it cannot.
func readCallBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCallBodyBytes)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body or larger than 64 KiB")
		return false
	}
	return true
}

// refuse answers 400 with err and reports whether there was one.
func refuse(w http.ResponseWriter, err error) bool {
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return true
	}
	return false
}

// callWrite runs one X Calls write as the account the request names.
func (s *Server) callWrite(w http.ResponseWriter, r *http.Request, op string, status int, act func(*xapi.XClient) (any, error)) {
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	res, err := act(cli)
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeJSON(w, status, map[string]any{"data": res})
}

// done is the reply of a write that returns nothing.
func done(status string) map[string]string { return map[string]string{"status": status} }

// createCall schedules an X Calls event.
func (s *Server) createCall(w http.ResponseWriter, r *http.Request) {
	var b callCreateBody
	if !readCallBody(w, r, &b) {
		return
	}
	call, err := b.request()
	if refuse(w, err) {
		return
	}
	s.callWrite(w, r, "scheduledCallsApiSchedule", http.StatusCreated, func(c *xapi.XClient) (any, error) {
		return c.ScheduleCall(call)
	})
}

// updateCall changes an event's occurrences.
func (s *Server) updateCall(w http.ResponseWriter, r *http.Request) {
	var b callUpdateBody
	if !readCallBody(w, r, &b) {
		return
	}
	t, err := callTarget(chi.URLParam(r, "id"), b.Scope, b.OccurrenceStart)
	if refuse(w, err) {
		return
	}
	p, err := b.patch()
	if refuse(w, err) {
		return
	}
	s.callWrite(w, r, "scheduledCallsApiUpdate", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("updated"), c.UpdateCall(t, p)
	})
}

// cancelCall cancels an event's occurrences; the target comes from the query.
func (s *Server) cancelCall(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var occ *int64
	if raw := q.Get("occurrence_start"); raw != "" {
		v, err := unixMinute("occurrence_start", raw)
		if refuse(w, err) {
			return
		}
		occ = &v
	}
	t, err := callTarget(chi.URLParam(r, "id"), q.Get("scope"), occ)
	if refuse(w, err) {
		return
	}
	notify, err := optBoolParam(q.Get("notify_by_email"))
	if refuse(w, err) {
		return
	}
	s.callWrite(w, r, "scheduledCallsApiCancel", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("cancelled"), c.CancelCall(t, notify)
	})
}

// optBoolParam reads true or false; an empty value is nil.
func optBoolParam(raw string) (*bool, error) {
	switch raw {
	case "":
		return nil, nil
	case "true", "false":
		v := raw == "true"
		return &v, nil
	}
	return nil, errors.New("notify_by_email must be true or false")
}

// rsvpCall answers an invitation.
func (s *Server) rsvpCall(w http.ResponseWriter, r *http.Request) {
	var b callRSVPBody
	if !readCallBody(w, r, &b) {
		return
	}
	t, err := callTarget(chi.URLParam(r, "id"), b.Scope, b.OccurrenceStart)
	if refuse(w, err) {
		return
	}
	if !slices.Contains(xapi.CallRSVPStatuses, b.Status) {
		writeError(w, http.StatusBadRequest, "status must be ACCEPTED, DECLINED or TENTATIVE")
		return
	}
	s.callWrite(w, r, "scheduledCallsApiRsvp", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("answered"), c.RSVPCall(t, b.Status)
	})
}

// setCallReminder sets the account's reminder on an event.
func (s *Server) setCallReminder(w http.ResponseWriter, r *http.Request) {
	var b callReminderBody
	if !readCallBody(w, r, &b) {
		return
	}
	t, err := callTarget(chi.URLParam(r, "id"), b.Scope, b.OccurrenceStart)
	if refuse(w, err) {
		return
	}
	if b.Minutes == nil {
		writeError(w, http.StatusBadRequest, "missing required field minutes")
		return
	}
	s.callWrite(w, r, "scheduledCallsApiSetEventReminder", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("updated"), c.SetCallReminder(t, *b.Minutes)
	})
}

// setCallMetadata sets the account's own color and hidden flag on an event.
func (s *Server) setCallMetadata(w http.ResponseWriter, r *http.Request) {
	var b callMetadataBody
	if !readCallBody(w, r, &b) {
		return
	}
	t, err := callTarget(chi.URLParam(r, "id"), b.Scope, b.OccurrenceStart)
	if refuse(w, err) {
		return
	}
	s.callWrite(w, r, "scheduledCallsApiSetEventMetadata", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("updated"), c.SetCallMetadata(t, b.Color, b.Hidden)
	})
}

// check refuses an external answer x.com could not take.
func (b externalRSVPBody) check() error {
	if !slices.Contains(xapi.CallProviders, b.Provider) {
		return errors.New("provider must be GOOGLE or OUTLOOK")
	}
	if strings.TrimSpace(b.ExternalID) == "" || len(b.ExternalID) > maxExternalIDBytes {
		return errors.New("external_id must be the external_id of a calendar read")
	}
	if !slices.Contains(xapi.CallRSVPStatuses, b.Status) {
		return errors.New("status must be ACCEPTED, DECLINED or TENTATIVE")
	}
	return nil
}

// rsvpExternalCall answers an event of a linked Google or Outlook calendar.
func (s *Server) rsvpExternalCall(w http.ResponseWriter, r *http.Request) {
	var b externalRSVPBody
	if !readCallBody(w, r, &b) {
		return
	}
	if refuse(w, b.check()) {
		return
	}
	s.callWrite(w, r, "scheduledCallsApiRespondExternal", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("answered"), c.RespondExternalCall(b.Provider, b.ExternalID, b.Status, b.AllOccurrences)
	})
}

// refreshCalendars asks x.com to read the linked calendars again.
func (s *Server) refreshCalendars(w http.ResponseWriter, r *http.Request) {
	s.callWrite(w, r, "scheduledCallsApiRefreshExternal", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("refreshed"), c.RefreshCalendars()
	})
}

// unlinkCalendar removes a linked calendar; the provider is matched without
// regard to case.
func (s *Server) unlinkCalendar(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToUpper(chi.URLParam(r, "provider"))
	if !slices.Contains(xapi.CallProviders, provider) {
		writeError(w, http.StatusBadRequest, "provider must be google or outlook")
		return
	}
	s.callWrite(w, r, "externalCalendarLinksUnlink", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return done("unlinked"), c.UnlinkCalendar(provider)
	})
}
