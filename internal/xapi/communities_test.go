package xapi

import (
	"slices"
	"testing"
)

// communityUserNode is a user result node in the newer schema the measured
// CommunityByRestId replies carry (core, avatar, relationship_counts).
func communityUserNode(id, handle string) string {
	return `{"__typename":"User","id":"VXNlcjox","rest_id":"` + id + `","core":{"screen_name":"` + handle +
		`","name":"` + handle + `"},"relationship_counts":{"followers":7,"following":3}}`
}

// communityNode is a CommunityByRestId result in the shape x.com sent for a
// real Community (measured live, values made synthetic). The facepile and the
// rules each hold one entry without an id, which must be dropped.
var communityNode = `{"__typename":"Community","id_str":"71","name":"Example Club",
  "description":"About examples","created_at":1646766287273,"member_count":120,"moderator_count":3,
  "join_policy":"RestrictedJoinRequestsRequireModeratorApproval","invites_policy":"ModeratorInvitesAllowed",
  "is_nsfw":false,"question":"Why join?","role":"Member","search_tags":["go","",7,"api"],
  "primary_community_topic":{"topic_id":"301","topic_name":"Technology"},
  "default_banner_media":{"media_info":{"original_img_url":"https://pbs.twimg.com/media/default.jpg"}},
  "rules":[{"rest_id":"81","name":"Stay on topic","description":"Posts about examples only"},
    {"name":"no id"},{"rest_id":"82","name":"Be kind"}],
  "creator_results":{"result":` + communityUserNode("11", "alice") + `},
  "admin_results":{"result":` + communityUserNode("12", "bob") + `},
  "members_facepile_results":[{"result":` + communityUserNode("13", "carol") + `},
    {"result":{"__typename":"User"}},{"result":` + communityUserNode("11", "alice") + `}]}`

// TestParseCommunity checks every field of the typed Community is read from
// the place the measured reply carries it.
func TestParseCommunity(t *testing.T) {
	c := parseCommunity(tweetResult(t, communityNode))
	if c == nil {
		t.Fatal("parseCommunity returned nil")
	}
	checkFields(t, []fieldCheck{
		{"ID", c.ID, "71"}, {"Name", c.Name, "Example Club"}, {"Description", c.Description, "About examples"},
		{"CreatedAt", c.CreatedAt, "2022-03-08T19:04:47Z"}, {"MemberCount", c.MemberCount, 120},
		{"ModeratorCount", c.ModeratorCount, 3},
		{"JoinPolicy", c.JoinPolicy, "RestrictedJoinRequestsRequireModeratorApproval"},
		{"InvitesPolicy", c.InvitesPolicy, "ModeratorInvitesAllowed"}, {"NSFW", c.NSFW, false},
		{"Question", c.Question, "Why join?"}, {"Role", c.Role, "Member"},
		{"TopicID", c.TopicID, "301"}, {"TopicName", c.TopicName, "Technology"},
		{"BannerURL", c.BannerURL, "https://pbs.twimg.com/media/default.jpg"},
	})
	if !slices.Equal(c.SearchTags, []string{"go", "api"}) {
		t.Errorf("SearchTags = %q; want [go api]", c.SearchTags)
	}
	want := []CommunityRule{{"81", "Stay on topic", "Posts about examples only"}, {"82", "Be kind", ""}}
	if !slices.Equal(c.Rules, want) {
		t.Errorf("Rules = %+v; want %+v", c.Rules, want)
	}
}

// TestParseCommunityUsers checks the creator, the admin and the members preview
// are full users, and a facepile entry without a rest_id is dropped.
func TestParseCommunityUsers(t *testing.T) {
	c := parseCommunity(tweetResult(t, communityNode))
	if c == nil || c.Creator == nil || c.Admin == nil {
		t.Fatalf("parseCommunity = %+v; want a Community with creator and admin", c)
	}
	var preview []string
	for _, u := range c.MembersPreview {
		preview = append(preview, u.RestID+":"+u.ScreenName)
	}
	checkFields(t, []fieldCheck{
		{"Creator", c.Creator.RestID + ":" + c.Creator.ScreenName, "11:alice"},
		{"Creator.FollowersCount", c.Creator.FollowersCount, 7},
		{"Admin", c.Admin.RestID + ":" + c.Admin.ScreenName, "12:bob"},
	})
	if !slices.Equal(preview, []string{"13:carol", "11:alice"}) {
		t.Errorf("MembersPreview = %q; want [13:carol 11:alice]", preview)
	}
}

// TestParseCommunityBanner checks the moderators' own banner wins over the
// default one x.com assigns.
func TestParseCommunityBanner(t *testing.T) {
	node := `{"__typename":"Community","id_str":"71",
	  "custom_banner_media":{"media_info":{"original_img_url":"https://pbs.twimg.com/community_banner_img/71/own"}},
	  "default_banner_media":{"media_info":{"original_img_url":"https://pbs.twimg.com/media/default.jpg"}}}`
	c := parseCommunity(tweetResult(t, node))
	if c == nil || c.BannerURL != "https://pbs.twimg.com/community_banner_img/71/own" {
		t.Fatalf("parseCommunity = %+v; want the custom banner", c)
	}
	if c.Rules == nil || c.SearchTags == nil || c.MembersPreview == nil || c.Creator != nil {
		t.Errorf("empty lists must be [] and a missing creator nil: %+v", c)
	}
}

// TestParseCommunityUnavailable checks a result that is no readable Community
// gives nil: x.com's reply for an unknown id (measured on 0, 1 and int64 max),
// a Community without an id, and an id that is no digit run.
func TestParseCommunityUnavailable(t *testing.T) {
	cases := map[string]string{
		"unknown id":  `{"__typename":"CommunityUnavailable"}`,
		"with reason": `{"__typename":"CommunityUnavailable","reason":"Unavailable"}`,
		"no id":       `{"__typename":"Community","name":"Example Club"}`,
		"path id":     `{"__typename":"Community","id_str":"../71","name":"Example Club"}`,
		"no type":     `{"id_str":"71","name":"Example Club"}`,
	}
	for name, node := range cases {
		if c := parseCommunity(tweetResult(t, node)); c != nil {
			t.Errorf("%s: parseCommunity = %+v; want nil", name, c)
		}
	}
}
