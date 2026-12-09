package server

import (
	"net/http"
	"testing"
)

// communityReads are the /v1/communities/{communityId} GET paths under test.
var communityReads = []string{"", "/tweets", "/media", "/hashtags/x", "/members", "/moderators"}

// TestCommunityReadsRefuseBadID checks an id x.com cannot read (not a digit
// run, or past int64) is a 400 on every community read and both branches, and
// never reaches x.com. x.com answers such an id with no data, so the info route
// gave 502 and the timelines and user lists gave an empty 200.
func TestCommunityReadsRefuseBadID(t *testing.T) {
	bad := []string{"abc", "12a", "-5", "%2B12", "%00", "9223372036854775808"}
	for _, sub := range communityReads {
		for _, id := range bad {
			for _, accept := range []string{mediaJSON, mediaRaw} {
				rec := &opRecorder{t: t, body: `{"data":{}}`}
				url := "/v1/communities/" + id + sub
				if w := serveIDReads(t, rec, "/v1/communities/{communityId}", url, "Accept", accept); w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
					t.Errorf("%s (%s): status %d ops %v; want 400 and no x.com call", url, accept, w.Code, rec.ops)
				}
			}
		}
	}
}

// TestCommunityReadsAcceptNumericID checks the id guard lets a numeric id
// through to x.com on every community read.
func TestCommunityReadsAcceptNumericID(t *testing.T) {
	for _, sub := range communityReads {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		serveIDReads(t, rec, "/v1/communities/{communityId}", "/v1/communities/12"+sub)
		if len(rec.ops) != 1 {
			t.Errorf("/v1/communities/12%s: ops %v; want one x.com call", sub, rec.ops)
		}
	}
}
