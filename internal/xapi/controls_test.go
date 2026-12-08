package xapi

import (
	"encoding/json"
	"fmt"
	"testing"
)

// ecText renders an EditControl as one comparable string; nil pointers print
// as "nil" so a missing value stays distinct from a zero value.
func ecText(ec *EditControl) string {
	if ec == nil {
		return "none"
	}
	n := "nil"
	if ec.EditsRemaining != nil {
		n = fmt.Sprint(*ec.EditsRemaining)
	}
	return fmt.Sprintf("%v|%s|%s|%s", ec.EditTweetIDs, ec.EditableUntil, n, flagText(ec.IsEditEligible))
}

// TestParseEditControl covers the three edit_control shapes measured live on
// TweetResultByRestId and UserTweets: an unedited tweet (flat), the newest
// version of an edited tweet (values under edit_control_initial, next to
// initial_tweet_id) and an older version (flat, full id list). x.com sends
// editable_until_msecs and edits_remaining as numeric strings. 1700000000000 ms
// is 2023-11-14T22:13:20Z.
func TestParseEditControl(t *testing.T) {
	cases := []struct {
		name, raw, want string
	}{
		{"unedited", `{"edit_tweet_ids":["11"],"editable_until_msecs":"1700000000000","edits_remaining":"5","is_edit_eligible":false}`,
			"[11]|2023-11-14T22:13:20Z|5|false"},
		{"newest version", `{"edit_control_initial":{"edit_tweet_ids":["11","12"],"editable_until_msecs":"1700000000000","edits_remaining":"4","is_edit_eligible":true},"initial_tweet_id":"11"}`,
			"[11 12]|2023-11-14T22:13:20Z|4|true"},
		{"older version", `{"edit_tweet_ids":["11","12"],"editable_until_msecs":"1700000000000","edits_remaining":"4","is_edit_eligible":true}`,
			"[11 12]|2023-11-14T22:13:20Z|4|true"},
		{"no edits left", `{"edit_tweet_ids":["11"],"edits_remaining":"0"}`, "[11]||0|nil"},
		{"numbers instead of strings", `{"editable_until_msecs":1700000000000,"edits_remaining":3}`, "[]|2023-11-14T22:13:20Z|3|nil"},
		{"missing block", `null`, "none"},
		{"empty block", `{}`, "none"},
		{"block not an object", `"yes"`, "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkFields(t, []fieldCheck{{"EditControl", ecText(parseEditControl(decodeAny(t, c.raw))), c.want}})
		})
	}
}

// TestParseEditControlHostile checks every value of the wrong type or range is
// dropped on its own, never read as a zero value or passed through.
func TestParseEditControlHostile(t *testing.T) {
	cases := []struct {
		name, raw, want string
	}{
		{"ids not an array", `{"edit_tweet_ids":"11","is_edit_eligible":true}`, "[]||nil|true"},
		{"id not a string", `{"edit_tweet_ids":["11",12],"is_edit_eligible":true}`, "[]||nil|true"},
		{"id not numeric", `{"edit_tweet_ids":["11","x12"],"is_edit_eligible":true}`, "[]||nil|true"},
		{"time not numeric", `{"editable_until_msecs":"soon","is_edit_eligible":true}`, "[]||nil|true"},
		{"time negative", `{"editable_until_msecs":"-1700000000000","is_edit_eligible":true}`, "[]||nil|true"},
		{"time zero", `{"editable_until_msecs":0,"is_edit_eligible":true}`, "[]||nil|true"},
		{"count not numeric", `{"edits_remaining":"four","is_edit_eligible":true}`, "[]||nil|true"},
		{"count negative", `{"edits_remaining":"-1","is_edit_eligible":true}`, "[]||nil|true"},
		{"count fractional", `{"edits_remaining":1.5,"is_edit_eligible":true}`, "[]||nil|true"},
		{"eligible not boolean", `{"edits_remaining":"2","is_edit_eligible":"true"}`, "[]||2|nil"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkFields(t, []fieldCheck{{"EditControl", ecText(parseEditControl(decodeAny(t, c.raw))), c.want}})
		})
	}
}

// TestReplySettings checks the conversation_control policy mapping. The v2
// values come from the X API v2 reply_settings set; each policy's meaning comes
// from the web client's reply-option labels (ByInvitation "Only accounts you
// mention can reply", Community "Accounts you follow can reply", Subscribers
// "Only Subscribers can reply", Verified "Only Verified accounts can reply").
// x.com sends no block when anyone can reply.
func TestReplySettings(t *testing.T) {
	cases := []struct {
		name, raw, want string
	}{
		{"no block", `null`, "everyone"},
		{"ByInvitation", `{"policy":"ByInvitation"}`, "mentionedUsers"},
		{"Community", `{"policy":"Community"}`, "following"},
		{"Subscribers", `{"policy":"Subscribers"}`, "subscribers"},
		{"Verified", `{"policy":"Verified"}`, "verified"},
		{"no v2 value", `{"policy":"MyNetwork"}`, "MyNetwork"},
		{"policy not a string", `{"policy":7}`, ""},
		{"block not an object", `"Community"`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkFields(t, []fieldCheck{{"ReplySettings", replySettings(decodeAny(t, c.raw)), c.want}})
		})
	}
}

// TestParseTweetControls checks parseTweet reads edit_control from the tweet
// node and conversation_control from legacy, as measured live.
func TestParseTweetControls(t *testing.T) {
	const raw = `{"__typename":"Tweet","rest_id":"12",
	  "edit_control":{"edit_control_initial":{"edit_tweet_ids":["11","12"],"editable_until_msecs":"1700000000000","edits_remaining":"4","is_edit_eligible":true},"initial_tweet_id":"11"},
	  "legacy":{"id_str":"12","full_text":"hi","conversation_control":{"policy":"Community","conversation_owner_results":{"result":{"__typename":"User"}}}}}`
	tw := parseTweet(tweetResult(t, raw))
	if tw == nil {
		t.Fatal("parseTweet returned nil")
	}
	checkFields(t, []fieldCheck{
		{"EditControl", ecText(tw.EditControl), "[11 12]|2023-11-14T22:13:20Z|4|true"},
		{"ReplySettings", tw.ReplySettings, "following"},
	})
}

// TestPublicTiersControls checks the syndication tier reads both blocks (it
// carries a flat edit_control and conversation_control.policy, measured live)
// and the FxTwitter tier, which carries neither, reports them as unknown.
func TestPublicTiersControls(t *testing.T) {
	var st synTweet
	raw := `{"id_str":"12","text":"hi","user":{"screen_name":"alice"},
	  "edit_control":{"initial_tweet_id":"11","edit_tweet_ids":["11","12"],"editable_until_msecs":"1700000000000","edits_remaining":"4","is_edit_eligible":true},
	  "conversation_control":{"policy":"ByInvitation"}}`
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("syndication unmarshal: %v", err)
	}
	var plain synTweet
	if err := json.Unmarshal([]byte(`{"id_str":"13","text":"hi","user":{"screen_name":"alice"}}`), &plain); err != nil {
		t.Fatalf("syndication unmarshal: %v", err)
	}
	syn, open := synTweetToModel(st), synTweetToModel(plain)
	fx := fxTweetToModel(&fxTweet{ID: "12", Text: "hi", Author: fxAuthor{ScreenName: "alice"}})
	checkFields(t, []fieldCheck{
		{"syndication EditControl", ecText(syn.EditControl), "[11 12]|2023-11-14T22:13:20Z|4|true"},
		{"syndication ReplySettings", syn.ReplySettings, "mentionedUsers"},
		{"syndication open ReplySettings", open.ReplySettings, "everyone"},
		{"fxtwitter EditControl", ecText(fx.EditControl), "none"},
		{"fxtwitter ReplySettings", fx.ReplySettings, ""},
	})
}

func decodeAny(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}
