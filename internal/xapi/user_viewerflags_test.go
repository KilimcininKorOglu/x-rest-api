package xapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// userFlagNames lists the relationship_perspectives keys x.com sends on a user
// node, in the order the tests below check them (measured live on
// UserByScreenName, Followers, Following, SearchTimeline people, community
// members and moderators, and the authors in UserTweets).
var userFlagNames = []string{"following", "followed_by", "blocking", "blocked_by", "muting"}

// perspectives renders a relationship_perspectives object with every key false
// except the ones named in on.
func perspectives(on ...string) string {
	parts := make([]string, 0, len(userFlagNames))
	for _, name := range userFlagNames {
		v := "false"
		for _, o := range on {
			if o == name {
				v = "true"
			}
		}
		parts = append(parts, `"`+name+`":`+v)
	}
	return "{" + strings.Join(parts, ",") + `,"live_following":false}`
}

// userPayload wraps one user node as a UserByScreenName reply. rp and dm are
// the raw JSON of relationship_perspectives and dm_permissions; an empty string
// leaves the key out.
func userPayload(rp, dm string) string {
	node := `"__typename":"User","rest_id":"101","core":{"screen_name":"alice","name":"Alice"}`
	if rp != "" {
		node += `,"relationship_perspectives":` + rp
	}
	if dm != "" {
		node += `,"dm_permissions":` + dm
	}
	return `{"data":{"user":{"result":{` + node + `}}}}`
}

// userViewerChecks lists the six viewer flags of u against want, in the order
// following, followed_by, blocking, blocked_by, muting, can_dm.
func userViewerChecks(u *XUser, want [6]string) []fieldCheck {
	return []fieldCheck{
		{"ViewerFollowing", flagText(u.ViewerFollowing), want[0]},
		{"ViewerFollowedBy", flagText(u.ViewerFollowedBy), want[1]},
		{"ViewerBlocking", flagText(u.ViewerBlocking), want[2]},
		{"ViewerBlockedBy", flagText(u.ViewerBlockedBy), want[3]},
		{"ViewerMuting", flagText(u.ViewerMuting), want[4]},
		{"ViewerCanDM", flagText(u.ViewerCanDM), want[5]},
	}
}

// TestParseUserViewerFlags covers relationship_perspectives and
// dm_permissions.can_dm. Each "only" row sets one flag, so a read from the
// wrong key fails. A missing or null node, or a value that is not a JSON
// boolean, must stay unknown (nil), never become false.
func TestParseUserViewerFlags(t *testing.T) {
	const f, tr, none = "false", "true", "nil"
	cases := []struct {
		name   string
		rp, dm string
		want   [6]string
	}{
		{"only following", perspectives("following"), `{"can_dm":false}`, [6]string{tr, f, f, f, f, f}},
		{"only followed_by", perspectives("followed_by"), `{"can_dm":false}`, [6]string{f, tr, f, f, f, f}},
		{"only blocking", perspectives("blocking"), `{"can_dm":false}`, [6]string{f, f, tr, f, f, f}},
		{"only blocked_by", perspectives("blocked_by"), `{"can_dm":false}`, [6]string{f, f, f, tr, f, f}},
		{"only muting", perspectives("muting"), `{"can_dm":false}`, [6]string{f, f, f, f, tr, f}},
		{"only can_dm", perspectives(), `{"can_dm":true}`, [6]string{f, f, f, f, f, tr}},
		{"nodes missing", "", "", [6]string{none, none, none, none, none, none}},
		{"nodes null", "null", "null", [6]string{none, none, none, none, none, none}},
		{"dm null", perspectives("following"), "null", [6]string{tr, f, f, f, f, none}},
		{"not booleans", `{"following":"true","followed_by":1,"blocking":null,"blocked_by":{},"muting":[]}`,
			`{"can_dm":"true"}`, [6]string{none, none, none, none, none, none}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := parseUserByScreenName(decode(t, userPayload(c.rp, c.dm)))
			if u == nil {
				t.Fatal("parseUserByScreenName returned nil")
			}
			checkFields(t, userViewerChecks(u, c.want))
		})
	}
}

// TestUserViewerFlagsJSON checks false is written (it is a known answer) while
// an unknown flag is left out of the JSON.
func TestUserViewerFlagsJSON(t *testing.T) {
	u := parseUserByScreenName(decode(t, userPayload(perspectives(), "null")))
	if u == nil {
		t.Fatal("parseUserByScreenName returned nil")
	}
	b, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{"viewer_following", "viewer_followed_by", "viewer_blocking", "viewer_blocked_by", "viewer_muting"} {
		if !strings.Contains(s, `"`+key+`":false`) {
			t.Errorf("%s:false missing from %s", key, s)
		}
	}
	if strings.Contains(s, "viewer_can_dm") {
		t.Errorf("unknown viewer_can_dm must be omitted, got %s", s)
	}
}

// TestFetchUserGuestDropsViewerFlags checks a guest-token profile read reports
// no viewer flags. Measured live: a guest read of UserByScreenName carries
// relationship_perspectives with every value false and dm_permissions null;
// with no account those false values mean unknown. The second row sends a
// can_dm value too, so the guest path must drop it rather than rely on null.
func TestFetchUserGuestDropsViewerFlags(t *testing.T) {
	none := [6]string{"nil", "nil", "nil", "nil", "nil", "nil"}
	for _, dm := range []string{"null", `{"can_dm":false}`} {
		t.Run("dm "+dm, func(t *testing.T) {
			body := userPayload(perspectives(), dm)
			sess := &Session{client: &bodyClient{body: body}, guestTok: "guest", guestExp: time.Now().Add(time.Hour)}
			u, err := sess.FetchUserGuest("alice")
			if err != nil {
				t.Fatalf("FetchUserGuest: %v", err)
			}
			checkFields(t, userViewerChecks(u, none))
		})
	}
}
