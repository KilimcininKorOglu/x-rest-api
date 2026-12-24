package xapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// Scopes of a write to a repeating event: one occurrence, it and every later
// one, or the whole series.
const (
	CallScopeThis              = "THIS"
	CallScopeThisAndFollowing  = "THIS_AND_FOLLOWING"
	CallScopeAll               = "ALL"
	defaultCallDurationMinutes = 60 // the X Calls app's length for a call without an end
	MaxCallReminderMinutes     = 10080
)

// CallScopes, CallRSVPStatuses, CallColors and CallProviders are the values
// the X Calls app sends for each field.
var (
	CallScopes       = []string{CallScopeThis, CallScopeThisAndFollowing, CallScopeAll}
	CallRSVPStatuses = []string{"ACCEPTED", "DECLINED", "TENTATIVE"}
	CallColors       = []string{"GRAY", "RED", "ORANGE", "YELLOW", "GREEN", "TEAL", "BLUE", "PURPLE", "MAGENTA"}
	CallProviders    = []string{"GOOGLE", "OUTLOOK"}
)

// CallRoomRef is a meeting room to book: its calendar id and name.
type CallRoomRef struct {
	CalendarID string `json:"calendar_id"`
	Name       string `json:"name"`
}

// NewCall is an X Calls event to schedule. Start is unix seconds on a whole
// minute. Empty Title, Description and RRule leave the field out; a zero
// DurationMinutes means 60. NotifyByEmail nil sends x.com no choice.
type NewCall struct {
	Start           int64
	DurationMinutes int
	TimeZone        string
	Title           string
	Description     string
	RRule           string
	AttendeeIDs     []string
	GuestEmails     []string
	Rooms           []CallRoomRef
	NotifyByEmail   *bool
}

// ScheduledCall is what x.com returns for a new event.
type ScheduledCall struct {
	ID         string `json:"id"`
	MeetingURL string `json:"meeting_url"`
}

// CallTarget names the occurrences a write acts on: OccurrenceStart is the
// occurrence's slot in unix seconds (nil sends null, which only scope ALL
// takes).
type CallTarget struct {
	EventID         string
	OccurrenceStart *int64
	Scope           string
}

// CallPatch is a change to an event. A nil field is left as it is; an empty
// RRule stops a repeat and an empty, non-nil AttendeeIDs removes every
// invitee.
type CallPatch struct {
	Start           *int64
	TimeZone        string
	DurationMinutes *int
	Title           *string
	Description     *string
	RRule           *string
	AttendeeIDs     []string
	GuestEmails     []string
	Rooms           []CallRoomRef
	NotifyByEmail   *bool
}

// ScheduleCall creates an X Calls event and returns its id and meeting link.
// Empty invitee lists are left out, as the X Calls app does.
func (c *XClient) ScheduleCall(n NewCall) (ScheduledCall, error) {
	dur := n.DurationMinutes
	if dur == 0 {
		dur = defaultCallDurationMinutes
	}
	event := map[string]any{
		"start_min":         unixMinutes(n.Start),
		"duration_min":      dur,
		"title":             orNull(n.Title),
		"description":       orNull(n.Description),
		"tz":                n.TimeZone,
		"attendee_user_ids": listOrNull(n.AttendeeIDs),
		"kind":              map[string]any{"calling": map[string]any{}},
	}
	if n.RRule != "" {
		event["rrule"] = n.RRule
	}
	if len(n.GuestEmails) > 0 {
		event["guest_emails"] = n.GuestEmails
	}
	if len(n.Rooms) > 0 {
		event["rooms"] = n.Rooms
	}
	vars := callWindowVars(&n.Start, dur)
	vars["event"] = event
	vars["emailGuests"] = boolOrNull(n.NotifyByEmail)
	payload, err := c.mutate("scheduledCallsApiSchedule", vars)
	if err != nil {
		return ScheduledCall{}, err
	}
	ev := asMap(dig(payload, "data", "calendar_schedule_event", "event"))
	id := asString(ev["rest_id"])
	if id == "" {
		return ScheduledCall{}, replyErrorf("scheduledCallsApiSchedule: no event id in the reply: %s", responseErr(payload))
	}
	occ := asSlice(ev["occurrences"])
	url := ""
	if len(occ) > 0 {
		url = asString(dig(asMap(occ[0]), "kind", "meeting_url"))
	}
	return ScheduledCall{ID: id, MeetingURL: url}, nil
}

// UpdateCall changes the targeted occurrences. Invitee lists take the shapes
// the X Calls app sends on an update; an empty attendee list is sent as the
// account alone, as the app does, which needs one Viewer read.
func (c *XClient) UpdateCall(t CallTarget, p CallPatch) error {
	event, err := c.patchEvent(p)
	if err != nil {
		return err
	}
	vars := t.vars()
	vars["event"] = event
	vars["emailGuests"] = boolOrNull(p.NotifyByEmail)
	dur := defaultCallDurationMinutes
	if p.DurationMinutes != nil {
		dur = *p.DurationMinutes
	}
	start := p.Start
	if start == nil {
		start = t.OccurrenceStart
	}
	maps.Copy(vars, callWindowVars(start, dur))
	return c.mutateEvent("scheduledCallsApiUpdate", "calendar_update_event", vars)
}

// patchEvent builds the event object of an update from the fields set.
func (c *XClient) patchEvent(p CallPatch) (map[string]any, error) {
	event := map[string]any{}
	if p.Start != nil {
		event["start_min"] = unixMinutes(*p.Start)
		event["tz"] = p.TimeZone
	}
	setIf(event, "duration_min", p.DurationMinutes)
	setIf(event, "title", p.Title)
	setIf(event, "description", p.Description)
	setIf(event, "rrule", p.RRule)
	if p.GuestEmails != nil {
		event["guest_emails"] = map[string]any{"addresses": p.GuestEmails}
	}
	if p.Rooms != nil {
		event["rooms"] = map[string]any{"rooms": p.Rooms}
	}
	if p.AttendeeIDs == nil {
		return event, nil
	}
	ids := p.AttendeeIDs
	if len(ids) == 0 {
		me, err := c.Me()
		if err != nil {
			return nil, fmt.Errorf("scheduledCallsApiUpdate: read the account's id: %w", err)
		}
		ids = []string{me.RestID}
	}
	event["attendee_user_ids"] = ids
	return event, nil
}

// CancelCall cancels the targeted occurrences.
func (c *XClient) CancelCall(t CallTarget, notifyByEmail *bool) error {
	vars := t.vars()
	vars["emailGuests"] = boolOrNull(notifyByEmail)
	return c.mutateSuccess("scheduledCallsApiCancel", "calendar_cancel_event", vars)
}

// RSVPCall answers an invitation with ACCEPTED, DECLINED or TENTATIVE.
func (c *XClient) RSVPCall(t CallTarget, status string) error {
	vars := t.vars()
	vars["status"] = status
	maps.Copy(vars, callWindowVars(t.OccurrenceStart, defaultCallDurationMinutes))
	return c.mutateEvent("scheduledCallsApiRsvp", "calendar_rsvp_event", vars)
}

// SetCallReminder sets the account's reminder, minutes before the start (0 to
// 10080, the range the X Calls app allows).
func (c *XClient) SetCallReminder(t CallTarget, minutes int) error {
	if minutes < 0 || minutes > MaxCallReminderMinutes {
		return fmt.Errorf("%w: reminder must be 0 to %d minutes", ErrBadInput, MaxCallReminderMinutes)
	}
	vars := t.vars()
	vars["notifyBeforeMin"] = minutes
	maps.Copy(vars, callWindowVars(t.OccurrenceStart, defaultCallDurationMinutes))
	return c.mutateEvent("scheduledCallsApiSetEventReminder", "calendar_set_event_reminder", vars)
}

// SetCallMetadata replaces the account's own color and hidden flag on the
// targeted occurrences. An empty color and hidden false clear both. The value
// is stored as a JSON string that every calendar read decodes, so the color
// must be one the X Calls app offers.
func (c *XClient) SetCallMetadata(t CallTarget, color string, hidden bool) error {
	if color != "" && !slices.Contains(CallColors, color) {
		return fmt.Errorf("%w: unknown color %q", ErrBadInput, color)
	}
	meta := map[string]any{}
	if color != "" {
		meta["color"] = color
	}
	if hidden {
		meta["hidden"] = true
	}
	vars := t.vars()
	vars["metadata"] = nil
	if len(meta) > 0 {
		b, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		vars["metadata"] = string(b)
	}
	maps.Copy(vars, callWindowVars(t.OccurrenceStart, defaultCallDurationMinutes))
	return c.mutateEvent("scheduledCallsApiSetEventMetadata", "calendar_set_event_metadata", vars)
}

// RespondExternalCall answers an event of a linked Google or Outlook calendar.
func (c *XClient) RespondExternalCall(provider, externalID, status string, allOccurrences bool) error {
	return c.mutateSuccess("scheduledCallsApiRespondExternal", "calendar_respond_external_event", map[string]any{
		"provider": provider, "externalId": externalID, "status": status, "allOccurrences": allOccurrences,
	})
}

// RefreshCalendars asks x.com to read the linked calendars again.
func (c *XClient) RefreshCalendars() error {
	payload, err := c.mutate("scheduledCallsApiRefreshExternal", map[string]any{"fromMin": nil, "toMin": nil})
	if err != nil {
		return err
	}
	if _, ok := dig(payload, "data", "calendar_refresh_external").([]any); !ok {
		return replyErrorf("scheduledCallsApiRefreshExternal: no occurrence list in the reply: %s", responseErr(payload))
	}
	return nil
}

// UnlinkCalendar removes the linked Google or Outlook calendar.
func (c *XClient) UnlinkCalendar(provider string) error {
	return c.mutateSuccess("externalCalendarLinksUnlink", "calendar_unlink_external", map[string]any{"provider": provider})
}

// vars gives the target's eventId, occurrenceStartMin and scope.
func (t CallTarget) vars() map[string]any {
	var slot any
	if t.OccurrenceStart != nil {
		slot = unixMinutes(*t.OccurrenceStart)
	}
	return map[string]any{"eventId": t.EventID, "occurrenceStartMin": slot, "scope": t.Scope}
}

// callWindowVars gives the window the reply lists occurrences for: from the
// start for the duration, or nulls without a start, as the X Calls app sends.
func callWindowVars(start *int64, durationMinutes int) map[string]any {
	if start == nil {
		return map[string]any{"fromMin": nil, "toMin": nil}
	}
	return CallWindow(*start, *start+int64(durationMinutes)*60)
}

// mutateEvent sends a write whose reply holds the changed event, and fails
// when the event's id is missing.
func (c *XClient) mutateEvent(op, root string, vars map[string]any) error {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", root, "event", "rest_id")) == "" {
		return replyErrorf("%s: no event in the reply: %s", op, responseErr(payload))
	}
	return nil
}

// mutateSuccess sends a write whose reply is {success}, and fails unless it
// is true.
func (c *XClient) mutateSuccess(op, root string, vars map[string]any) error {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return err
	}
	if ok, isBool := dig(payload, "data", root, "success").(bool); !isBool || !ok {
		return replyErrorf("%s: x.com did not take the change: %s", op, responseErr(payload))
	}
	return nil
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func listOrNull(ids []string) any {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func boolOrNull(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

// setIf sets key to *v when v is not nil.
func setIf[T any](m map[string]any, key string, v *T) {
	if v != nil {
		m[key] = *v
	}
}
