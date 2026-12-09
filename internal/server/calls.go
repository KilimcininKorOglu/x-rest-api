package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// defaultCallWindow is the span of a calendar read without to.
const defaultCallWindow = 30 * 24 * time.Hour

// Limits of X-Count on the people search: the X Calls app asks for 8, and
// x.com returned 50 people for 50 (measured).
const (
	defaultCallPeople = 8
	maxCallPeople     = 50
)

// callWindowBody is the JSON body of the calendar searches; both fields are
// optional.
type callWindowBody struct {
	From *int64 `json:"from" doc:"Start of the window in unix seconds, a multiple of 60 (default: now, rounded down to the minute)."`
	To   *int64 `json:"to" doc:"End of the window in unix seconds, a multiple of 60 and after from (default: from plus 30 days)."`
}

// callPeopleBody is the JSON body of POST /v1/calls/people/search.
type callPeopleBody struct {
	Q string `json:"q" doc:"Text to search names and handles for (required)."`
}

// checkMinute refuses a time that is not unix seconds on a whole minute,
// because x.com keeps calendar times in minutes.
func checkMinute(name string, n int64) error {
	if n < 0 || n%60 != 0 {
		return errors.New(name + " must be unix seconds, a non-negative multiple of 60")
	}
	return nil
}

// window resolves the calendar window. x.com answers a window whose end is not
// after its start with an empty list and no error (measured), so that is an
// error here.
func (b callWindowBody) window(now time.Time) (int64, int64, error) {
	from := now.Unix() / 60 * 60
	if b.From != nil {
		from = *b.From
	}
	to := from + int64(defaultCallWindow/time.Second)
	if b.To != nil {
		to = *b.To
	}
	if err := errors.Join(checkMinute("from", from), checkMinute("to", to)); err != nil {
		return 0, 0, err
	}
	if to <= from {
		return 0, 0, errors.New("to must be after from")
	}
	return from, to, nil
}

// readCallWindow reads a callWindowBody and answers 400 for a bad window.
func readCallWindow(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	var b callWindowBody
	if !readQuery(w, r, &b) {
		return 0, 0, false
	}
	from, to, err := b.window(time.Now())
	if refuse(w, err) {
		return 0, 0, false
	}
	return from, to, true
}

// asList adapts a typed list result with no cursor into the readFn shape.
func asList[T any](items []T, err error) (any, string, error) {
	return items, "", err
}

// getCalls serves the account's X Calls calendar.
func (s *Server) getCalls(w http.ResponseWriter, r *http.Request) {
	from, to, ok := readCallWindow(w, r)
	if !ok {
		return
	}
	s.serveRead(w, r, true, "scheduledCallsApiList", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "scheduledCallsApiList", xapi.CallWindow(from, to), "", 0)
		}
		return asList(c.CalendarEvents(from, to))
	})
}

// userCalls serves the busy times another account's calendar shows the account.
func (s *Server) userCalls(w http.ResponseWriter, r *http.Request) {
	from, to, ok := readCallWindow(w, r)
	if !ok {
		return
	}
	handle := chi.URLParam(r, "handle")
	const op = "scheduledCallsApiListUser"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawForUser(c, op, handle, func(uid string) map[string]any {
				vars := xapi.CallWindow(from, to)
				vars["restId"] = uid
				return vars
			}, "", 0)
		}
		uid, err := c.ResolveUID(handle)
		if err != nil {
			return nil, "", err
		}
		return asList(c.UserCalendarEvents(uid, from, to))
	})
}

// callPeople serves the X Calls invite search. X-Count is checked by the
// route's negotiation against callPeopleCount.
func (s *Server) callPeople(w http.ResponseWriter, r *http.Request) {
	var b callPeopleBody
	if !readQuery(w, r, &b) {
		return
	}
	text, count := strings.TrimSpace(b.Q), countParam(r)
	if text == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	const op = "scheduledCallsApiSearchPeople"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, op, map[string]any{"query": text, "count": count}, "", 0)
		}
		return asList(c.CallPeople(text, count))
	})
}

// calendarLinks serves the Google and Outlook calendars linked to the account.
func (s *Server) calendarLinks(w http.ResponseWriter, r *http.Request) {
	const op = "externalCalendarLinksList"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, op, map[string]any{}, "", 0)
		}
		return asList(c.CalendarLinks())
	})
}
