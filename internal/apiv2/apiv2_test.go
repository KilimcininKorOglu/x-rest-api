package apiv2

import (
	"net/url"
	"reflect"
	"testing"

	"x-rest-api/internal/xapi"
)

// parseFrom builds a Selection from a raw query string.
func parseFrom(t *testing.T, raw string) Selection {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("parse query %q: %v", raw, err)
	}
	return ParseSelection(q)
}

func TestParseSelectionDefaults(t *testing.T) {
	sel := parseFrom(t, "")
	for _, k := range defaultTweetFields {
		if !sel.Tweet[k] {
			t.Errorf("default tweet field %q missing", k)
		}
	}
	for _, k := range defaultUserFields {
		if !sel.User[k] {
			t.Errorf("default user field %q missing", k)
		}
	}
	if len(sel.Expansions) != 0 {
		t.Errorf("expected no expansions, got %v", sel.Expansions)
	}
}

func TestParseSelectionAddsAndTrims(t *testing.T) {
	sel := parseFrom(t, "tweet.fields=created_at,+public_metrics+&expansions=author_id")
	if !sel.Tweet["created_at"] || !sel.Tweet["public_metrics"] {
		t.Errorf("requested tweet fields not merged: %v", sel.Tweet)
	}
	if !sel.Tweet["id"] {
		t.Error("default id dropped after merge")
	}
	if !sel.Expansions["author_id"] {
		t.Error("author_id expansion not parsed")
	}
}

// TestTweetObjectEditHistory checks edit_history_tweet_ids lists every version
// of an edited tweet, oldest first, in both versions (the X API v2 edit-posts
// example lists ["1234567890", "1234567891"] on the original and the edit), and
// only the tweet's own id when it carries no edit data.
func TestTweetObjectEditHistory(t *testing.T) {
	ec := &xapi.EditControl{EditTweetIDs: []string{"11", "12"}}
	for _, id := range []string{"11", "12"} {
		got := TweetObject(xapi.Tweet{RestID: id, Text: "x", EditControl: ec}, parseFrom(t, ""))["edit_history_tweet_ids"]
		if !reflect.DeepEqual(got, []string{"11", "12"}) {
			t.Errorf("tweet %s edit_history_tweet_ids = %v; want [11 12]", id, got)
		}
	}
	plain := TweetObject(xapi.Tweet{RestID: "13", Text: "y"}, parseFrom(t, ""))["edit_history_tweet_ids"]
	if !reflect.DeepEqual(plain, []string{"13"}) {
		t.Errorf("unedited edit_history_tweet_ids = %v; want [13]", plain)
	}
	empty := TweetObject(xapi.Tweet{RestID: "14", Text: "z", EditControl: &xapi.EditControl{}}, parseFrom(t, ""))["edit_history_tweet_ids"]
	if !reflect.DeepEqual(empty, []string{"14"}) {
		t.Errorf("empty-list edit_history_tweet_ids = %v; want [14]", empty)
	}
}

func TestTweetObjectDefaultSet(t *testing.T) {
	tw := xapi.Tweet{RestID: "123", Text: "hi", CreatedAt: "Wed Oct 10 20:19:24 +0000 2018", Lang: "en"}
	obj := TweetObject(tw, parseFrom(t, ""))
	if obj["id"] != "123" || obj["text"] != "hi" {
		t.Fatalf("default fields wrong: %v", obj)
	}
	if _, ok := obj["edit_history_tweet_ids"]; !ok {
		t.Error("edit_history_tweet_ids always required")
	}
	if _, ok := obj["created_at"]; ok {
		t.Error("created_at emitted without being selected")
	}
	if _, ok := obj["lang"]; ok {
		t.Error("lang emitted without being selected")
	}
}

func TestTweetObjectSelectedFields(t *testing.T) {
	tw := xapi.Tweet{
		RestID: "1", Text: "x", AuthorID: "9",
		CreatedAt: "Wed Oct 10 20:19:24 +0000 2018", Lang: "en",
		LikeCount: 5, ViewCount: 7,
	}
	obj := TweetObject(tw, parseFrom(t, "tweet.fields=created_at,author_id,lang,public_metrics"))
	if obj["created_at"] != "2018-10-10T20:19:24.000Z" {
		t.Errorf("created_at not ISO 8601: %v", obj["created_at"])
	}
	if obj["author_id"] != "9" || obj["lang"] != "en" {
		t.Errorf("selected scalars wrong: %v", obj)
	}
	pm, ok := obj["public_metrics"].(map[string]any)
	if !ok {
		t.Fatalf("public_metrics missing: %v", obj)
	}
	if pm["like_count"] != 5 || pm["impression_count"] != 7 {
		t.Errorf("public_metrics mapping wrong: %v", pm)
	}
}

func TestTweetObjectPaidPartnership(t *testing.T) {
	tw := xapi.Tweet{RestID: "1", Text: "x", IsPaidPartnership: true}
	obj := TweetObject(tw, parseFrom(t, "tweet.fields=is_paid_partnership"))
	if obj["is_paid_partnership"] != true {
		t.Errorf("is_paid_partnership not emitted when selected: %v", obj)
	}
	if _, ok := TweetObject(tw, parseFrom(t, ""))["is_paid_partnership"]; ok {
		t.Error("is_paid_partnership emitted without being selected")
	}
	plain := xapi.Tweet{RestID: "1", Text: "x"}
	if _, ok := TweetObject(plain, parseFrom(t, "tweet.fields=is_paid_partnership"))["is_paid_partnership"]; ok {
		t.Error("is_paid_partnership emitted on a tweet without the label")
	}
}

// TestTweetObjectViewerFlags checks the viewer_* extensions: emitted only when
// tweet.fields names them, false is emitted as false, and an unknown (nil) value
// is left out.
func TestTweetObjectViewerFlags(t *testing.T) {
	yes, no := true, false
	tw := xapi.Tweet{RestID: "1", Text: "x", ViewerLiked: &yes, ViewerRetweeted: &no}
	obj := TweetObject(tw, parseFrom(t, "tweet.fields=viewer_liked,viewer_retweeted,viewer_bookmarked"))
	if obj["viewer_liked"] != true || obj["viewer_retweeted"] != false {
		t.Errorf("viewer_liked/viewer_retweeted = %v/%v; want true/false", obj["viewer_liked"], obj["viewer_retweeted"])
	}
	if _, ok := obj["viewer_bookmarked"]; ok {
		t.Error("viewer_bookmarked emitted for an unknown value")
	}
	saved := xapi.Tweet{RestID: "2", Text: "y", ViewerBookmarked: &no}
	if got := TweetObject(saved, parseFrom(t, "tweet.fields=viewer_bookmarked"))["viewer_bookmarked"]; got != false {
		t.Errorf("viewer_bookmarked = %v; want false", got)
	}
	plain := TweetObject(tw, parseFrom(t, ""))
	for _, k := range []string{"viewer_liked", "viewer_retweeted", "viewer_bookmarked"} {
		if _, ok := plain[k]; ok {
			t.Errorf("%s emitted without being selected", k)
		}
	}
}

// TestTweetObjectCommunityID checks the X API v2 tweet field community_id (a
// string in the v2 Tweet object): emitted only when tweet.fields names it, and
// left out for a tweet posted outside a Community.
func TestTweetObjectCommunityID(t *testing.T) {
	sel := parseFrom(t, "tweet.fields=community_id")
	if got := TweetObject(xapi.Tweet{RestID: "1", Text: "x", CommunityID: "71"}, sel)["community_id"]; got != "71" {
		t.Errorf("community_id = %v; want 71", got)
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "2", Text: "y"}, sel)["community_id"]; ok {
		t.Error("community_id emitted for a tweet outside a Community")
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "3", Text: "z", CommunityID: "71"}, parseFrom(t, ""))["community_id"]; ok {
		t.Error("community_id emitted without being selected")
	}
}

// TestTweetObjectPossiblySensitive checks the X API v2 tweet field
// possibly_sensitive (a boolean in the v2 Tweet object): emitted only when
// tweet.fields names it, false is emitted as false, and an unknown (nil) value,
// which x.com leaves out on plain text tweets, is left out.
func TestTweetObjectPossiblySensitive(t *testing.T) {
	yes, no := true, false
	sel := parseFrom(t, "tweet.fields=possibly_sensitive")
	if got := TweetObject(xapi.Tweet{RestID: "1", Text: "x", PossiblySensitive: &yes}, sel)["possibly_sensitive"]; got != true {
		t.Errorf("possibly_sensitive = %v; want true", got)
	}
	if got := TweetObject(xapi.Tweet{RestID: "2", Text: "y", PossiblySensitive: &no}, sel)["possibly_sensitive"]; got != false {
		t.Errorf("possibly_sensitive = %v; want false", got)
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "3", Text: "z"}, sel)["possibly_sensitive"]; ok {
		t.Error("possibly_sensitive emitted for an unknown value")
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "4", Text: "w", PossiblySensitive: &yes}, parseFrom(t, ""))["possibly_sensitive"]; ok {
		t.Error("possibly_sensitive emitted without being selected")
	}
}

// TestTweetObjectEditControls checks the X API v2 edit_controls field: emitted
// only when tweet.fields names it, with is_edit_eligible, editable_until in the
// v2 millisecond ISO 8601 form and edits_remaining (0 included), and left out
// when the tweet carries no edit data.
func TestTweetObjectEditControls(t *testing.T) {
	yes, zero := true, 0
	tw := xapi.Tweet{RestID: "12", Text: "x", EditControl: &xapi.EditControl{
		EditTweetIDs: []string{"11", "12"}, EditableUntil: "2023-11-14T22:13:20Z", EditsRemaining: &zero, IsEditEligible: &yes,
	}}
	got := TweetObject(tw, parseFrom(t, "tweet.fields=edit_controls"))["edit_controls"]
	want := map[string]any{"is_edit_eligible": true, "editable_until": "2023-11-14T22:13:20.000Z", "edits_remaining": 0}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("edit_controls = %v; want %v", got, want)
	}
	if _, ok := TweetObject(tw, parseFrom(t, ""))["edit_controls"]; ok {
		t.Error("edit_controls emitted without being selected")
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "13", Text: "y"}, parseFrom(t, "tweet.fields=edit_controls"))["edit_controls"]; ok {
		t.Error("edit_controls emitted for a tweet with no edit data")
	}
}

// TestTweetObjectReplySettings checks reply_settings is emitted only when
// tweet.fields names it and only with a value of the X API v2 set (everyone,
// mentionedUsers, following, subscribers, verified).
func TestTweetObjectReplySettings(t *testing.T) {
	sel := parseFrom(t, "tweet.fields=reply_settings")
	for _, v := range []string{"everyone", "mentionedUsers", "following", "subscribers", "verified"} {
		if got := TweetObject(xapi.Tweet{RestID: "1", Text: "x", ReplySettings: v}, sel)["reply_settings"]; got != v {
			t.Errorf("reply_settings = %v; want %s", got, v)
		}
	}
	for _, v := range []string{"MyNetwork", ""} {
		if got, ok := TweetObject(xapi.Tweet{RestID: "1", Text: "x", ReplySettings: v}, sel)["reply_settings"]; ok {
			t.Errorf("reply_settings = %v emitted for %q, which has no v2 value", got, v)
		}
	}
	if _, ok := TweetObject(xapi.Tweet{RestID: "1", Text: "x", ReplySettings: "following"}, parseFrom(t, ""))["reply_settings"]; ok {
		t.Error("reply_settings emitted without being selected")
	}
}

// TestTweetObjectPromoted checks the ad extensions follow the rule of the other
// extensions: emitted only when tweet.fields names them and the tweet is an ad.
func TestTweetObjectPromoted(t *testing.T) {
	ad := xapi.Tweet{RestID: "1", Text: "x", Promoted: true, AdvertiserScreenName: "acmebrand"}
	obj := TweetObject(ad, parseFrom(t, "tweet.fields=promoted,advertiser_screen_name"))
	if obj["promoted"] != true || obj["advertiser_screen_name"] != "acmebrand" {
		t.Errorf("ad fields not emitted when selected: %v", obj)
	}
	bare := TweetObject(ad, parseFrom(t, ""))
	if _, ok := bare["promoted"]; ok {
		t.Error("promoted emitted without being selected")
	}
	if _, ok := bare["advertiser_screen_name"]; ok {
		t.Error("advertiser_screen_name emitted without being selected")
	}
	plain := TweetObject(xapi.Tweet{RestID: "1", Text: "x"}, parseFrom(t, "tweet.fields=promoted,advertiser_screen_name"))
	if _, ok := plain["promoted"]; ok {
		t.Error("promoted emitted on a tweet that is no ad")
	}
}

func TestTweetObjectIsAI(t *testing.T) {
	tw := xapi.Tweet{RestID: "1", Text: "x", IsAI: true}
	obj := TweetObject(tw, parseFrom(t, "tweet.fields=is_ai"))
	if obj["is_ai"] != true {
		t.Errorf("is_ai not emitted when selected: %v", obj)
	}
	if _, ok := TweetObject(tw, parseFrom(t, ""))["is_ai"]; ok {
		t.Error("is_ai emitted without being selected")
	}
	plain := xapi.Tweet{RestID: "1", Text: "x"}
	if _, ok := TweetObject(plain, parseFrom(t, "tweet.fields=is_ai"))["is_ai"]; ok {
		t.Error("is_ai emitted on a tweet without the label")
	}
}

func TestTweetObjectUnknownFieldIgnored(t *testing.T) {
	tw := xapi.Tweet{RestID: "1", Text: "x"}
	obj := TweetObject(tw, parseFrom(t, "tweet.fields=non_public_metrics,context_annotations"))
	if _, ok := obj["non_public_metrics"]; ok {
		t.Error("field with no source value must not be emitted")
	}
	if len(obj) != 3 {
		t.Errorf("expected only the default set, got %v", obj)
	}
}

func TestUserObjectSelectedFields(t *testing.T) {
	u := xapi.XUser{
		RestID: "44", Name: "Jack", ScreenName: "jack",
		Description: "ceo", Protected: false, Verified: true,
		FollowersCount: 100, FriendsCount: 3, StatusesCount: 9,
		PinnedTweetIDs: []string{"555"},
	}
	obj := UserObject(u, parseFrom(t, "user.fields=description,verified,public_metrics,pinned_tweet_id"))
	if obj["id"] != "44" || obj["username"] != "jack" {
		t.Fatalf("default user fields wrong: %v", obj)
	}
	if obj["description"] != "ceo" || obj["verified"] != true {
		t.Errorf("selected user fields wrong: %v", obj)
	}
	if obj["pinned_tweet_id"] != "555" {
		t.Errorf("pinned_tweet_id wrong: %v", obj["pinned_tweet_id"])
	}
	pm, ok := obj["public_metrics"].(map[string]any)
	if !ok || pm["following_count"] != 3 || pm["tweet_count"] != 9 {
		t.Errorf("user public_metrics mapping wrong: %v", obj["public_metrics"])
	}
}

// TestUserObjectURLIsProfileWebsite checks v2 user.url is the link set in the
// profile (X API v2: "The URL specified in the user's profile") with its
// expanded form under entities.url.urls, and never the x.com profile page.
func TestUserObjectURLIsProfileWebsite(t *testing.T) {
	u := xapi.XUser{
		RestID: "44", Name: "Example", ScreenName: "example", URL: "https://x.com/example",
		Website: &xapi.TextLink{URL: "https://example.com", Text: "example.com", TCoURL: "https://t.co/abc"},
	}
	obj := UserObject(u, parseFrom(t, "user.fields=url,entities"))
	if obj["url"] != "https://t.co/abc" {
		t.Errorf("url = %v, want the profile website t.co link", obj["url"])
	}
	ent, _ := obj["entities"].(map[string]any)
	urls, _ := asTestMap(ent["url"])["urls"].([]map[string]any)
	if len(urls) != 1 || urls[0]["expanded_url"] != "https://example.com" {
		t.Errorf("entities.url.urls = %v, want one entry expanding to https://example.com", ent["url"])
	}

	u.Website = nil
	obj = UserObject(u, parseFrom(t, "user.fields=url,entities"))
	if _, ok := obj["url"]; ok {
		t.Errorf("url = %v for a profile with no website, want it absent", obj["url"])
	}
}

func asTestMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func TestToISO8601(t *testing.T) {
	cases := map[string]string{
		"Wed Oct 10 20:19:24 +0000 2018": "2018-10-10T20:19:24.000Z",
		"":                               "",
		"not a date":                     "",
	}
	for in, want := range cases {
		if got := toISO8601(in); got != want {
			t.Errorf("toISO8601(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestResolveReferencedTweetsNoClient(t *testing.T) {
	tweets := []xapi.Tweet{{
		RestID:    "1",
		Text:      "quote",
		Quoted:    &xapi.Tweet{RestID: "2", Text: "orig"},
		Retweeted: &xapi.Tweet{RestID: "3", Text: "rt"},
	}}
	sel := parseFrom(t, "expansions=referenced_tweets.id")
	inc, err := Resolve(tweets, nil, sel, nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if inc == nil || len(inc.Tweets) != 2 {
		t.Fatalf("expected 2 referenced tweets, got %v", inc)
	}
}

func TestResolveDedupesReferencedTweets(t *testing.T) {
	shared := &xapi.Tweet{RestID: "9", Text: "shared"}
	tweets := []xapi.Tweet{
		{RestID: "1", Quoted: shared},
		{RestID: "2", Quoted: shared},
	}
	sel := parseFrom(t, "expansions=referenced_tweets.id")
	inc, err := Resolve(tweets, nil, sel, nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if inc == nil || len(inc.Tweets) != 1 {
		t.Fatalf("expected 1 deduped referenced tweet, got %v", inc)
	}
}

func TestResolveEmptyWhenNoExpansion(t *testing.T) {
	tweets := []xapi.Tweet{{RestID: "1", Quoted: &xapi.Tweet{RestID: "2"}}}
	inc, err := Resolve(tweets, nil, parseFrom(t, ""), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if inc != nil {
		t.Errorf("expected nil includes without expansions, got %v", inc)
	}
}

func TestMissingErrors(t *testing.T) {
	objs := []map[string]any{{"id": "1"}, {"id": "3"}}
	errs := MissingErrors([]string{"1", "2", "3", "4"}, objs, "id", "tweet", "id")
	if len(errs) != 2 {
		t.Fatalf("expected 2 missing, got %d: %+v", len(errs), errs)
	}
	if errs[0].Value != "2" || errs[1].Value != "4" {
		t.Errorf("missing values wrong: %+v", errs)
	}
	if errs[0].ResourceType != "tweet" || errs[0].Type != typeResourceNotFound {
		t.Errorf("missing error shape wrong: %+v", errs[0])
	}
}

func TestMissingErrorsCaseInsensitiveUsername(t *testing.T) {
	objs := []map[string]any{{"username": "jack"}}
	errs := MissingErrors([]string{"Jack", "nobody"}, objs, "username", "user", "username")
	if len(errs) != 1 || errs[0].Value != "nobody" {
		t.Fatalf("case-insensitive match failed: %+v", errs)
	}
}

func TestListObjectSelectedFields(t *testing.T) {
	l := xapi.List{
		ID: "77", Name: "friends", Description: "close friends",
		CreatedBy: "12", MemberCount: 4, SubscriberCount: 9, Private: true,
	}
	obj := ListObject(l, parseFrom(t, "list.fields=description,owner_id,private,member_count,follower_count"))
	if obj["id"] != "77" || obj["name"] != "friends" {
		t.Fatalf("default list fields wrong: %v", obj)
	}
	if obj["description"] != "close friends" || obj["owner_id"] != "12" {
		t.Errorf("selected list scalars wrong: %v", obj)
	}
	if obj["private"] != true || obj["member_count"] != 4 || obj["follower_count"] != 9 {
		t.Errorf("list counts/flags wrong: %v", obj)
	}
}

func TestListObjectDefaultSet(t *testing.T) {
	l := xapi.List{ID: "1", Name: "n", Description: "d", MemberCount: 5}
	obj := ListObject(l, parseFrom(t, ""))
	if len(obj) != 2 || obj["id"] != "1" || obj["name"] != "n" {
		t.Errorf("default list set must be id+name only: %v", obj)
	}
}

func TestSpaceObjectSelectedFields(t *testing.T) {
	sp := xapi.Space{
		ID: "1X", State: "TimedOut", Title: "hi", CreatorID: "9",
		CreatedAt: 1788356176144, EndedAt: "1788370046348", LiveListeners: 415,
	}
	obj := SpaceObject(sp, parseFrom(t, "space.fields=title,creator_id,created_at,ended_at,participant_count,host_ids"))
	if obj["id"] != "1X" || obj["state"] != "TimedOut" {
		t.Fatalf("default space set wrong: %v", obj)
	}
	if obj["title"] != "hi" || obj["creator_id"] != "9" || obj["participant_count"] != 415 {
		t.Errorf("selected space fields wrong: %v", obj)
	}
	if obj["created_at"] != "2026-09-02T13:36:16.144Z" {
		t.Errorf("created_at ms->ISO wrong: %v", obj["created_at"])
	}
	hosts, ok := obj["host_ids"].([]string)
	if !ok || len(hosts) != 1 || hosts[0] != "9" {
		t.Errorf("host_ids wrong: %v", obj["host_ids"])
	}
}

func TestSpaceObjectDefaultSet(t *testing.T) {
	sp := xapi.Space{ID: "1", State: "Running", Title: "hidden"}
	obj := SpaceObject(sp, parseFrom(t, ""))
	if len(obj) != 2 || obj["id"] != "1" || obj["state"] != "Running" {
		t.Errorf("default space set must be id+state only: %v", obj)
	}
}

func TestNotFoundEnvelope(t *testing.T) {
	env := NotFound("tweet", "id", "123")
	if len(env.Errors) != 1 {
		t.Fatalf("expected one error, got %v", env.Errors)
	}
	e := env.Errors[0]
	if e.ResourceType != "tweet" || e.Value != "123" || e.Type != typeResourceNotFound {
		t.Errorf("not-found error fields wrong: %+v", e)
	}
}
