package xapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// membershipPage is a synthetic ListMemberships page in the measured shape: one
// TimelineTwitterList entry and a Bottom cursor under data.user.result.timeline.
// x.com also sends a 214 error for every list's default banner beside the data.
func membershipPage(listID, name, next string) string {
	return fmt.Sprintf(`{"data":{"user":{"result":{"__typename":"User","timeline":{"timeline":{"instructions":[
  {"type":"TimelineClearCache"},
  {"type":"TimelineAddEntries","entries":[
    {"entryId":"list-%[1]s","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineTwitterList","list":{
      "id_str":"%[1]s","name":"%[2]s","member_count":7,"subscriber_count":3,"mode":"Public","is_member":false,
      "user_results":{"result":{"rest_id":"4001"}}}}}},
    {"entryId":"cursor-bottom-%[3]s","content":{"entryType":"TimelineTimelineCursor","cursorType":"Bottom","value":"%[3]s"}}
  ]}]}}}}},
 "errors":[{"code":214,"message":"BadRequest: com.twitter.strato.serialization.DecodeException",
   "path":["user","result","timeline","timeline","instructions",1,"entries",0,"content","itemContent","list","default_banner_media_results","result"]}]}`, listID, name, next)
}

// membershipRecorder serves page one without a cursor and page two for cursor
// c1, and records the path and variables of every request.
type membershipRecorder struct {
	bodyClient
	t     *testing.T
	paths []string
	vars  []map[string]any
}

func (r *membershipRecorder) Do(req *http.Request) (*http.Response, error) {
	var vars map[string]any
	if err := json.Unmarshal([]byte(req.URL.Query().Get("variables")), &vars); err != nil {
		r.t.Fatalf("variables of %s: %v", req.URL, err)
	}
	r.paths = append(r.paths, req.URL.Path)
	r.vars = append(r.vars, vars)
	r.body = membershipPage("3001", "Alpha", "c1")
	if asString(vars["cursor"]) == "c1" {
		r.body = membershipPage("3002", "Beta", "c2")
	}
	return r.bodyClient.Do(req)
}

// TestUnknownHandleIsUserNotFound checks a handle x.com answers with an empty
// user makes a handle-keyed read fail with ErrUserNotFound, which the server
// maps to 404, and sends no second request.
func TestUnknownHandleIsUserNotFound(t *testing.T) {
	rec := &pathRecorder{body: `{"data":{"user":{}}}`}
	c := NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	_, _, err := c.ListMemberships("nobody_example", 5, "")
	if !errors.Is(err, ErrUserNotFound) {
		t.Errorf("ListMemberships(unknown) error = %v, want ErrUserNotFound", err)
	}
	if want := []string{"UserByScreenName"}; !slices.Equal(rec.ops, want) {
		t.Errorf("ops sent = %v, want %v", rec.ops, want)
	}
}

// pathRecorder answers every request with one body and records each op name.
type pathRecorder struct {
	bodyClient
	ops []string
}

func (r *pathRecorder) Do(req *http.Request) (*http.Response, error) {
	r.ops = append(r.ops, path.Base(req.URL.Path))
	return r.bodyClient.Do(req)
}

// TestListMemberships checks the lists a user is on are read with the user's id,
// paged by the Bottom cursor, and parsed even though x.com sends a banner
// decode error beside every list. Every page asks for 100 whatever count is,
// because x.com fills only part of the page size it is sent.
func TestListMemberships(t *testing.T) {
	rec := &membershipRecorder{t: t}
	c := NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	got, next, err := c.ListMemberships("12", 2, "")
	if err != nil {
		t.Fatalf("ListMemberships: %v", err)
	}
	if len(rec.vars) != 2 || len(got) != 2 {
		t.Fatalf("requests = %d, lists = %d; want 2 and 2", len(rec.vars), len(got))
	}
	checkFields(t, []fieldCheck{
		{"op", strings.HasSuffix(rec.paths[0], "/ListMemberships"), true},
		{"userId", rec.vars[0]["userId"], "12"},
		{"page 2 userId", rec.vars[1]["userId"], "12"},
		{"page 2 cursor", rec.vars[1]["cursor"], "c1"},
		{"page size", rec.vars[0]["count"], float64(100)},
		{"page 2 size", rec.vars[1]["count"], float64(100)},
		{"ids", got[0].ID + "," + got[1].ID, "3001,3002"},
		{"name", got[1].Name, "Beta"},
		{"members", got[0].MemberCount, 7},
		{"owner", got[0].CreatedBy, "4001"},
		{"next", next, "c2"},
	})
}
