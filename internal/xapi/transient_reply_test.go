package xapi

import (
	"errors"
	"io"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// Reply shapes x.com sends with HTTP 200. deadlineReply keeps the shape of a
// captured timed-out UserByScreenName reply: the data field is present but empty,
// and the error carries a name and no code.
const (
	deadlineReply = `{"data":{"user":{}},"errors":[{"extensions":{"kind":"ServiceLevel","name":"DeadlineExceeded","source":"Server"},` +
		`"kind":"ServiceLevel","message":"DeadlineExceeded: Unspecified","name":"DeadlineExceeded","path":["user","result"],"source":"Server"}]}`
	loadShedReply   = `{"errors":[{"code":-1,"message":"LoadShed: Unspecified"}]}`
	dependencyReply = `{"errors":[{"code":131,"message":"Dependency: Internal error"}]}`
	genericReply    = `{"data":{},"errors":[{"message":"LoadShed: Unspecified","name":"GenericError"}]}`
	partialReply    = `{"data":{"user":{"result":{"rest_id":"1"}}},"errors":[{"message":"DeadlineExceeded: Unspecified","name":"DeadlineExceeded"}]}`
	missingReply    = `{"data":{},"errors":[{"code":144,"message":"_Missing: No status found with that ID.","name":"GenericError"}]}`
	deniedReply     = `{"errors":[{"message":"Authorization: Denied by access control: unspecified reason"}]}`
	emptyReply      = `{"data":{"user":{}}}`

	// nestedReply keeps the shape of a captured list timeline read with a cursor
	// x.com cannot use: the empty field sits one level below data.
	nestedReply = `{"data":{"list":{"tweets_timeline":{}}},"errors":[{"extensions":{"kind":"Operational","name":"DependencyError","source":"Server"},` +
		`"kind":"Operational","message":"Dependency: Unspecified","name":"DependencyError","path":["list","tweets_timeline","timeline"],"source":"Server"}]}`
)

func decode200(t *testing.T, body string) (map[string]any, error) {
	t.Helper()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	payload, status, err := decodeGraphQL(resp, "UserByScreenName")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want the reply's 200", status)
	}
	return payload, err
}

// TestDecodeGraphQLReportsATimedOutReply checks a 200 reply with no data and a
// busy or timed-out backend comes back as a transient upstream error (code -1),
// so the pool tries another account instead of answering "not found".
func TestDecodeGraphQLReportsATimedOutReply(t *testing.T) {
	cases := map[string]struct{ body, msg string }{
		"name and empty field": {deadlineReply, "DeadlineExceeded: Unspecified"},
		"message only":         {loadShedReply, "LoadShed: Unspecified"},
		"own code":             {dependencyReply, "Dependency: Internal error"},
		"generic name":         {genericReply, "LoadShed: Unspecified"},
		"nested empty field":   {nestedReply, "Dependency: Unspecified"},
	}
	for name, c := range cases {
		payload, err := decode200(t, c.body)
		up, ok := errors.AsType[*UpstreamError](err)
		if !ok || payload != nil {
			t.Errorf("%s: got payload %v, err %v; want an UpstreamError", name, payload, err)
			continue
		}
		if up.Code != -1 || up.Status != http.StatusOK || up.Msg != c.msg {
			t.Errorf("%s: got code %d status %d msg %q; want -1, 200, %q", name, up.Code, up.Status, up.Msg, c.msg)
		}
	}
}

// TestDecodeGraphQLKeepsOtherReplies checks the replies that are not a timeout
// and not errors without data stay a payload: a partial result keeps its data,
// and an empty result with no errors is left for the caller to read.
func TestDecodeGraphQLKeepsOtherReplies(t *testing.T) {
	for name, body := range map[string]string{"partial data": partialReply, "empty": emptyReply} {
		payload, err := decode200(t, body)
		if err != nil || payload == nil {
			t.Errorf("%s: got payload %v, err %v; want the payload and no error", name, payload, err)
		}
	}
}

// TestDecodeGraphQLRefusesDataLessReplies checks a 200 reply with errors and no
// data is an error for every op, so a parsed read never takes it for an empty
// result: code 144 is ErrNotFound, a Permissions error is a 403 UpstreamError,
// and any other error is an UpstreamError that keeps status 200 (the server
// answers 502) and x.com's code.
func TestDecodeGraphQLRefusesDataLessReplies(t *testing.T) {
	if _, err := decode200(t, missingReply); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: got %v; want ErrNotFound", err)
	}
	permission := `{"data":{},"errors":[{"code":37,"message":"Authorization: User is not authorized to use bookmark collections.","extensions":{"kind":"Permissions"}}]}`
	cases := map[string]struct {
		body         string
		status, code int
	}{
		"denied":     {deniedReply, http.StatusOK, 0},
		"permission": {permission, http.StatusForbidden, 37},
		"locked":     {`{"data":{},"errors":[{"code":326,"message":"locked"}]}`, http.StatusOK, 326},
	}
	for name, c := range cases {
		payload, err := decode200(t, c.body)
		up, ok := errors.AsType[*UpstreamError](err)
		if !ok || payload != nil || up.Status != c.status || up.Code != c.code {
			t.Errorf("%s: got payload %v, err %v; want an UpstreamError with status %d code %d", name, payload, err, c.status, c.code)
		}
	}
}

// TestDecodeGraphQLNamedNotFound checks the codeless NotFound error the X Calls
// ops send for an unknown event id (shape measured on scheduledCallsApiCancel)
// is ErrNotFound, whether the name is at the top or only in extensions, and that
// a codeless error with another name stays an UpstreamError.
func TestDecodeGraphQLNamedNotFound(t *testing.T) {
	bodies := map[string]string{
		"measured":        `{"data":{},"errors":[{"message":"NotFound: unknown event_id","name":"NotFound","extensions":{"kind":"NonFatal","name":"NotFound","source":"Server"}}]}`,
		"extensions only": `{"data":{},"errors":[{"message":"NotFound: unknown event_id","extensions":{"name":"NotFound"}}]}`,
		"top only":        `{"data":{},"errors":[{"message":"NotFound: unknown event_id","name":"NotFound"}]}`,
	}
	for name, body := range bodies {
		if _, err := decode200(t, body); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: got %v; want ErrNotFound", name, err)
		}
	}
	other := `{"data":{},"errors":[{"message":"Internal","name":"InternalServerError","extensions":{"kind":"NonFatal","name":"InternalServerError"}}]}`
	if _, err := decode200(t, other); errors.Is(err, ErrNotFound) {
		t.Errorf("other name: got ErrNotFound; want an UpstreamError")
	} else if _, ok := errors.AsType[*UpstreamError](err); !ok {
		t.Errorf("other name: got %v; want an UpstreamError", err)
	}
}

// TestDecodeGraphQLInvalidArgument checks a reply whose only error is filed
// under InvalidArgument with no code is ErrBadInput (400), because x.com names
// a value the caller sent. The first two bodies are measured replies of
// scheduledCallsApiSchedule and scheduledCallsApiUpdate; the name may stand
// at the top or in extensions alone.
func TestDecodeGraphQLInvalidArgument(t *testing.T) {
	bodies := map[string]string{
		"bad rrule":       `{"errors":[{"extensions":{"kind":"Validation","name":"InvalidArgument","source":"Client"},"kind":"Validation","locations":[{"column":3,"line":2}],"message":"InvalidArgument: invalid rrule: RRule parsing error: ` + "`BOGUS`" + ` is not a valid frequency.","name":"InvalidArgument","path":["calendar_schedule_event"],"source":"Client"}]}`,
		"no occurrence":   `{"errors":[{"extensions":{"kind":"Validation","name":"InvalidArgument","source":"Client"},"kind":"Validation","message":"InvalidArgument: occurrence_start_min is not an occurrence of this series","name":"InvalidArgument"}]}`,
		"extensions only": `{"data":{},"errors":[{"message":"InvalidArgument: x","extensions":{"name":"InvalidArgument"}}]}`,
		"top only":        `{"data":{},"errors":[{"message":"InvalidArgument: x","name":"InvalidArgument"}]}`,
	}
	for name, body := range bodies {
		_, err := decode200(t, body)
		if !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: got %v; want ErrBadInput", name, err)
		}
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: got %v; want only ErrBadInput", name, err)
		}
	}
}

// TestDecodeGraphQLFailedPrecondition checks a reply whose only error is
// filed under FailedPrecondition with no code is ErrConflict (409), not the
// UpstreamError a 502 comes from. The first body is the measured reply of
// scheduledCallsApiSetEventReminder for a cancelled event; the name may stand
// at the top or in extensions alone.
func TestDecodeGraphQLFailedPrecondition(t *testing.T) {
	bodies := map[string]string{
		"measured":        `{"errors":[{"extensions":{"kind":"Validation","name":"FailedPrecondition","source":"Client"},"kind":"Validation","locations":[{"column":3,"line":2}],"message":"FailedPrecondition: event is cancelled","name":"FailedPrecondition"}]}`,
		"extensions only": `{"data":{},"errors":[{"message":"FailedPrecondition: no calendar linked","extensions":{"name":"FailedPrecondition"}}]}`,
		"top only":        `{"data":{},"errors":[{"message":"FailedPrecondition: no calendar linked","name":"FailedPrecondition"}]}`,
	}
	for name, body := range bodies {
		_, err := decode200(t, body)
		if !errors.Is(err, ErrConflict) {
			t.Errorf("%s: got %v; want ErrConflict", name, err)
		}
		if errors.Is(err, ErrNotFound) {
			t.Errorf("%s: got ErrNotFound; want only ErrConflict", name)
		}
	}
}
