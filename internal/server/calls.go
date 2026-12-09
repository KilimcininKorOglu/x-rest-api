package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/openapi"
	"x-rest-api/internal/xapi"
)

// defaultCallWindow is the span of a calendar read without ?to=.
const defaultCallWindow = 30 * 24 * time.Hour

// Limits of ?count= on the people search: the X Calls app asks for 8, and x.com
// returned 50 people for 50 (measured).
const (
	defaultCallPeople = 8
	maxCallPeople     = 50
)

// callWindowParams documents ?from= and ?to= on the calendar reads.
var callWindowParams = []openapi.Param{
	{Name: "from", In: "query", Type: "integer", Desc: "Start of the window in unix seconds, a multiple of 60 (default: now, rounded down to the minute)."},
	{Name: "to", In: "query", Type: "integer", Desc: "End of the window in unix seconds, a multiple of 60 and after from (default: from plus 30 days)."},
	rawOnlyParams[0],
}

// callPeopleParams documents the people search.
var callPeopleParams = []openapi.Param{
	{Name: "q", In: "query", Type: "string", Required: true, Desc: "Text to search names and handles for."},
	{Name: "count", In: "query", Type: "integer", Desc: "People to return, 1 to 50 (default 8); any other value is a 400."},
	rawOnlyParams[0],
}

// unixMinute reads a query value that must be unix seconds on a whole minute,
// because x.com keeps calendar times in minutes.
func unixMinute(name, raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 || n%60 != 0 {
		return 0, errors.New(name + " must be unix seconds, a non-negative multiple of 60")
	}
	return n, nil
}

// callWindow reads ?from= and ?to=. x.com answers a window whose end is not
// after its start with an empty list and no error (measured), so that is a 400.
func callWindow(r *http.Request, now time.Time) (int64, int64, error) {
	q := r.URL.Query()
	from := now.Unix() / 60 * 60
	if raw := q.Get("from"); raw != "" {
		v, err := unixMinute("from", raw)
		if err != nil {
			return 0, 0, err
		}
		from = v
	}
	to := from + int64(defaultCallWindow/time.Second)
	if raw := q.Get("to"); raw != "" {
		v, err := unixMinute("to", raw)
		if err != nil {
			return 0, 0, err
		}
		to = v
	}
	if to <= from {
		return 0, 0, errors.New("to must be after from")
	}
	return from, to, nil
}

// callPeopleQuery reads ?q= and ?count= for the people search.
func callPeopleQuery(r *http.Request) (string, int, error) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" {
		return "", 0, errors.New("missing required parameter q")
	}
	raw := q.Get("count")
	if raw == "" {
		return text, defaultCallPeople, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxCallPeople {
		return "", 0, errors.New("count must be a whole number from 1 to 50")
	}
	return text, n, nil
}

// asList adapts a typed list result with no cursor into the readFn shape.
func asList[T any](items []T, err error) (any, string, error) {
	return items, "", err
}

// getCalls serves the account's X Calls calendar.
func (s *Server) getCalls(w http.ResponseWriter, r *http.Request) {
	from, to, err := callWindow(r, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.serveRead(w, r, true, "scheduledCallsApiList", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "scheduledCallsApiList", xapi.CallWindow(from, to), "", 0)
		}
		return asList(c.CalendarEvents(from, to))
	})
}

// userCalls serves the busy times another account's calendar shows the account.
func (s *Server) userCalls(w http.ResponseWriter, r *http.Request) {
	from, to, err := callWindow(r, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	handle := chi.URLParam(r, "handle")
	const op = "scheduledCallsApiListUser"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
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

// callPeople serves the X Calls invite search.
func (s *Server) callPeople(w http.ResponseWriter, r *http.Request) {
	text, count, err := callPeopleQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	const op = "scheduledCallsApiSearchPeople"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, op, map[string]any{"query": text, "count": count}, "", 0)
		}
		return asList(c.CallPeople(text, count))
	})
}

// calendarLinks serves the Google and Outlook calendars linked to the account.
func (s *Server) calendarLinks(w http.ResponseWriter, r *http.Request) {
	const op = "externalCalendarLinksList"
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, op, map[string]any{}, "", 0)
		}
		return asList(c.CalendarLinks())
	})
}
