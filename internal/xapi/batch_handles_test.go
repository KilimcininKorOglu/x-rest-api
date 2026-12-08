package xapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// handlesBody is a synthetic UsersByScreenNames reply in the measured shape:
// data.users in the order sent, an unknown handle answered by an empty entry.
const handlesBody = `{"data":{"users":[
  {"result":{"__typename":"User","rest_id":"2001","core":{"screen_name":"alice","name":"Alice Example"}}},
  {},
  {"result":{"__typename":"User","rest_id":"2003","core":{"screen_name":"carol","name":"Carol Example"}}}
]}}`

// handleRecorder answers every request with handlesBody and records the path
// and the screen_names variable of each one.
type handleRecorder struct {
	bodyClient
	t     *testing.T
	paths []string
	names [][]string
}

func (r *handleRecorder) Do(req *http.Request) (*http.Response, error) {
	var vars struct {
		ScreenNames []string `json:"screen_names"`
	}
	if err := json.Unmarshal([]byte(req.URL.Query().Get("variables")), &vars); err != nil {
		r.t.Fatalf("variables of %s: %v", req.URL, err)
	}
	r.paths = append(r.paths, req.URL.Path)
	r.names = append(r.names, vars.ScreenNames)
	return r.bodyClient.Do(req)
}

func newHandleRecorder(t *testing.T) (*handleRecorder, *XClient) {
	rec := &handleRecorder{body: handlesBody, t: t}
	return rec, NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
}

func screenNamesOf(users []XUser) string {
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, u.ScreenName)
	}
	return strings.Join(names, ",")
}

// TestProfilesByHandlesOneCall checks many handles cost one UsersByScreenNames
// request, sent as bare handles in the order given (an @ prefix, spaces and a
// profile URL are reduced to the handle; one that ends up empty is dropped),
// and that the reply keeps its order with the unknown handle's entry skipped.
func TestProfilesByHandlesOneCall(t *testing.T) {
	rec, c := newHandleRecorder(t)
	got, err := c.ProfilesByHandles([]string{" @alice ", "https://x.com/bob", "@", "carol"})
	if err != nil {
		t.Fatalf("ProfilesByHandles: %v", err)
	}
	if len(rec.paths) != 1 {
		t.Fatalf("requests = %d, want 1", len(rec.paths))
	}
	checkFields(t, []fieldCheck{
		{"op", strings.HasSuffix(rec.paths[0], "/UsersByScreenNames"), true},
		{"screen_names", strings.Join(rec.names[0], ","), "alice,bob,carol"},
		{"users", screenNamesOf(got), "alice,carol"},
	})
}

// TestProfilesByHandlesCap checks a list over the 100-handle cap sends only the
// first 100.
func TestProfilesByHandlesCap(t *testing.T) {
	rec, c := newHandleRecorder(t)
	handles := make([]string, 0, 101)
	for i := 1; i <= 101; i++ {
		handles = append(handles, fmt.Sprintf("user%03d", i))
	}
	if _, err := c.ProfilesByHandles(handles); err != nil {
		t.Fatalf("ProfilesByHandles: %v", err)
	}
	if len(rec.names) != 1 {
		t.Fatalf("requests = %d, want 1", len(rec.names))
	}
	sent := rec.names[0]
	checkFields(t, []fieldCheck{
		{"sent", len(sent), 100},
		{"last sent", sent[len(sent)-1], "user100"},
	})
}

// TestProfilesByHandlesNoUsableHandle checks a list with no usable handle makes
// no request and answers an empty list, which encodes as [] rather than null.
func TestProfilesByHandlesNoUsableHandle(t *testing.T) {
	rec, c := newHandleRecorder(t)
	got, err := c.ProfilesByHandles([]string{"", "  ", "@"})
	if err != nil {
		t.Fatalf("ProfilesByHandles: %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	checkFields(t, []fieldCheck{
		{"requests", len(rec.paths), 0},
		{"json", string(raw), "[]"},
	})
}

// TestResolveHandlesOneCall checks the handle resolver maps the batch reply to
// {id, username} pairs in order, through the same single request.
func TestResolveHandlesOneCall(t *testing.T) {
	rec, c := newHandleRecorder(t)
	got, err := c.ResolveHandles([]string{"alice", "nobody", "carol"})
	if err != nil {
		t.Fatalf("ResolveHandles: %v", err)
	}
	checkFields(t, []fieldCheck{
		{"requests", len(rec.paths), 1},
		{"identities", fmt.Sprint(got), "[{2001 alice} {2003 carol}]"},
	})
}
