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
// keep today's meaning: a partial result keeps its data, and a missing tweet, a
// refused read or an empty result stay a plain payload for the caller to read.
func TestDecodeGraphQLKeepsOtherReplies(t *testing.T) {
	for name, body := range map[string]string{
		"partial data": partialReply, "missing": missingReply, "denied": deniedReply, "empty": emptyReply,
	} {
		payload, err := decode200(t, body)
		if err != nil || payload == nil {
			t.Errorf("%s: got payload %v, err %v; want the payload and no error", name, payload, err)
		}
	}
}
