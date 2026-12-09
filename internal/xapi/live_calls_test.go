//go:build live

package xapi

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// callLiveTitle marks the events this test creates.
const callLiveTitle = "x-rest-api live call test"

// readCallEvent reads the account's calendar until check holds for the event
// id (nil when the calendar does not list it), up to six reads five seconds
// apart, because x.com's calendar shows a write a few seconds late.
func readCallEvent(t *testing.T, c *XClient, id string, from, to int64, check func(*CalendarEvent) bool) *CalendarEvent {
	t.Helper()
	var ev *CalendarEvent
	for range 6 {
		events, err := c.CalendarEvents(from, to)
		if err != nil {
			t.Fatalf("CalendarEvents: %v", err)
		}
		ev = nil
		for i := range events {
			if events[i].ID == id {
				ev = &events[i]
			}
		}
		if check(ev) {
			return ev
		}
		time.Sleep(5 * time.Second)
	}
	t.Fatalf("event %s never reached the expected state; last read: %s", id, describeCallEvent(ev))
	return nil
}

// describeCallEvent names the state of each occurrence of ev for a failure
// message, without titles or people.
func describeCallEvent(ev *CalendarEvent) string {
	if ev == nil {
		return "not listed"
	}
	parts := make([]string, 0, len(ev.Occurrences))
	for _, o := range ev.Occurrences {
		parts = append(parts, fmt.Sprintf("{slot %d start %d %s color %q reminder %v}", o.OccurrenceStart, o.Start, o.Status, o.Color, o.ReminderMinutes))
	}
	return fmt.Sprintf("%d occurrences %v", len(ev.Occurrences), parts)
}

// allOccurrences reports whether ev is listed and every occurrence passes f.
func allOccurrences(ev *CalendarEvent, f func(CalendarOccurrence) bool) bool {
	if ev == nil || len(ev.Occurrences) == 0 {
		return false
	}
	for _, o := range ev.Occurrences {
		if !f(o) {
			return false
		}
	}
	return true
}

// TestLiveCallLifecycle schedules a two-day daily call without invitees,
// changes its title, sets a reminder, a color on one occurrence and an answer,
// and cancels it, reading the calendar back after each write. The call is
// cancelled whatever happens.
func TestLiveCallLifecycle(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	start := time.Now().Add(72*time.Hour).Unix() / 3600 * 3600
	from, to := start-3600, start+3*24*3600
	call, err := c.ScheduleCall(NewCall{Start: start, DurationMinutes: 30, TimeZone: "UTC", Title: callLiveTitle, RRule: "FREQ=DAILY;COUNT=2", NotifyByEmail: new(false)})
	if err != nil {
		t.Fatalf("ScheduleCall: %v", err)
	}
	cancelled := false
	t.Cleanup(func() {
		if !cancelled {
			if err := c.CancelCall(CallTarget{EventID: call.ID, Scope: CallScopeAll}, new(false)); err != nil {
				t.Errorf("cleanup cancel of %s: %v", call.ID, err)
			}
		}
	})
	if call.MeetingURL == "" {
		t.Errorf("no meeting link for %s", call.ID)
	}
	ev := readCallEvent(t, c, call.ID, from, to, func(e *CalendarEvent) bool { return e != nil && len(e.Occurrences) == 2 })
	liveCallWrites(t, c, call.ID, ev.Occurrences[0].OccurrenceStart, from, to)

	if err := c.CancelCall(CallTarget{EventID: call.ID, Scope: CallScopeAll}, new(false)); err != nil {
		t.Fatalf("CancelCall: %v", err)
	}
	cancelled = true
	readCallEvent(t, c, call.ID, from, to, func(e *CalendarEvent) bool {
		return e == nil || allOccurrences(e, func(o CalendarOccurrence) bool { return o.Status == "CANCELLED" })
	})
	checkNoLiveCallLeft(t, c, from, to)
}

// checkNoLiveCallLeft fails when an active occurrence of a call this test
// made, in this run or an earlier one, is still in the window.
func checkNoLiveCallLeft(t *testing.T, c *XClient, from, to int64) {
	t.Helper()
	events, err := c.CalendarEvents(from, to)
	if err != nil {
		t.Fatalf("CalendarEvents: %v", err)
	}
	for _, e := range events {
		for _, o := range e.Occurrences {
			if o.Status != "CANCELLED" && strings.HasPrefix(o.Title, callLiveTitle) {
				t.Errorf("event %s still has an active test occurrence at %d", e.ID, o.Start)
			}
		}
	}
}

// liveCallWrites runs the update, reminder, metadata and answer writes on the
// event and reads each back.
func liveCallWrites(t *testing.T, c *XClient, id string, first, from, to int64) {
	t.Helper()
	all := CallTarget{EventID: id, Scope: CallScopeAll}
	if err := c.UpdateCall(all, CallPatch{Title: new(callLiveTitle + " renamed")}); err != nil {
		t.Fatalf("UpdateCall: %v", err)
	}
	readCallEvent(t, c, id, from, to, func(e *CalendarEvent) bool {
		return allOccurrences(e, func(o CalendarOccurrence) bool { return o.Title == callLiveTitle+" renamed" })
	})
	if err := c.SetCallReminder(all, 15); err != nil {
		t.Fatalf("SetCallReminder: %v", err)
	}
	readCallEvent(t, c, id, from, to, func(e *CalendarEvent) bool {
		return allOccurrences(e, func(o CalendarOccurrence) bool { return o.ReminderMinutes != nil && *o.ReminderMinutes == 15 })
	})
	one := CallTarget{EventID: id, OccurrenceStart: &first, Scope: CallScopeThis}
	if err := c.SetCallMetadata(one, "BLUE", false); err != nil {
		t.Fatalf("SetCallMetadata: %v", err)
	}
	readCallEvent(t, c, id, from, to, func(e *CalendarEvent) bool {
		return e != nil && len(e.Occurrences) == 2 && e.Occurrences[0].Color == "BLUE" && e.Occurrences[1].Color == ""
	})
	if err := c.RSVPCall(all, "TENTATIVE"); err != nil {
		t.Fatalf("RSVPCall: %v", err)
	}
}
