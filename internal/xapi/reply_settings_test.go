package xapi

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
)

// writeSettings are the reply_settings values a caller may write, as the tweet
// reads show them.
var writeSettings = []string{"following", "mentionedUsers", "verified", "subscribers", "MyNetwork"}

// TestReplyModeReadsBackAsItsSetting checks every value a caller writes comes
// back under the same name when x.com reports the mode it was sent as policy,
// so a written value and a read value always match.
func TestReplyModeReadsBackAsItsSetting(t *testing.T) {
	for _, s := range writeSettings {
		mode, err := ReplyMode(s)
		if err != nil || mode == "" {
			t.Fatalf("ReplyMode(%q) = %q, %v; want a mode", s, mode, err)
		}
		if got := replySettings(map[string]any{"policy": mode}); got != s {
			t.Errorf("mode %q for %q reads back as %q", mode, s, got)
		}
	}
	if mode, err := ReplyMode("everyone"); mode != "" || err != nil {
		t.Errorf("ReplyMode(everyone) = %q, %v; want no mode", mode, err)
	}
	for _, bad := range []string{"", "Everyone", "Community", "ByInvitation", "premium", "bogus"} {
		if _, err := ReplyMode(bad); !errors.Is(err, ErrBadInput) {
			t.Errorf("ReplyMode(%q) error %v; want ErrBadInput", bad, err)
		}
	}
}

// TestSetReplySettingsSendsTheWebClientOps checks a limit is sent as
// ConversationControlChange with its mode and "everyone" as
// ConversationControlDelete, the two ops the web client's reply menu uses.
func TestSetReplySettingsSendsTheWebClientOps(t *testing.T) {
	change := &altClient{status: http.StatusOK, body: `{"data":{"tweet_conversation_control_put":"Done"}}`}
	if err := altXClient(change).SetReplySettings("20", "mentionedUsers"); err != nil {
		t.Fatalf("SetReplySettings(mentionedUsers): %v", err)
	}
	op, vars := sentOp(t, change)
	if want := map[string]any{"tweet_id": "20", "mode": "ByInvitation"}; op != "ConversationControlChange" || !reflect.DeepEqual(vars, want) {
		t.Errorf("limit sent %s %v; want ConversationControlChange %v", op, vars, want)
	}
	del := &altClient{status: http.StatusOK, body: `{"data":{"tweet_conversation_control_delete":"Done"}}`}
	if err := altXClient(del).SetReplySettings("20", "everyone"); err != nil {
		t.Fatalf("SetReplySettings(everyone): %v", err)
	}
	op, vars = sentOp(t, del)
	if want := map[string]any{"tweet_id": "20"}; op != "ConversationControlDelete" || !reflect.DeepEqual(vars, want) {
		t.Errorf("everyone sent %s %v; want ConversationControlDelete %v", op, vars, want)
	}
	none := &altClient{status: http.StatusOK, body: `{"data":{}}`}
	if err := altXClient(none).SetReplySettings("20", "Community"); !errors.Is(err, ErrBadInput) || len(none.reqs) != 0 {
		t.Errorf("unknown value: error %v, %d requests; want ErrBadInput and none", err, len(none.reqs))
	}
}

// TestSetReplySettingsErrors checks the replies x.com gave live: an id that
// names no tweet (code 214 "BadRequest: Tweet not found") is ErrNotFound,
// another account's tweet (code 37, kind Permissions) is a 403, any other 214
// stays an upstream error, and a reply without "Done" is a failure.
func TestSetReplySettingsErrors(t *testing.T) {
	const missing = `{"data":{},"errors":[{"code":214,"kind":"Validation","extensions":{"code":214,"kind":"Validation"},"message":"BadRequest: Tweet not found"}]}`
	const other214 = `{"data":{},"errors":[{"code":214,"kind":"Validation","extensions":{"code":214,"kind":"Validation"},"message":"BadRequest: Something else"}]}`
	const notAuthor = `{"data":{},"errors":[{"code":37,"kind":"Permissions","extensions":{"code":37,"kind":"Permissions"},"message":"Authorization: Viewer is not the author"}]}`
	for _, setting := range []string{"following", "everyone"} {
		call := func(body string) error {
			return altXClient(&altClient{status: http.StatusOK, body: body}).SetReplySettings("20", setting)
		}
		if err := call(missing); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s, unknown tweet: %v; want ErrNotFound", setting, err)
		}
		if err := call(other214); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s, other code 214: %v; want an upstream error, not ErrNotFound", setting, err)
		}
		if up, ok := errors.AsType[*UpstreamError](call(notAuthor)); !ok || up.Status != http.StatusForbidden {
			t.Errorf("%s, not the author: %+v; want an UpstreamError with status 403", setting, up)
		}
		if err := call(`{"data":{"tweet_conversation_control_put":"Failed","tweet_conversation_control_delete":""}}`); err == nil {
			t.Errorf("%s without Done: no error; want a failure", setting)
		}
	}
}

// TestPostTweetSendsConversationControl checks a reply_settings value reaches
// CreateTweet as conversation_control {mode}, the composer's shape, and that
// "" and "everyone" send no control.
func TestPostTweetSendsConversationControl(t *testing.T) {
	cases := map[string]any{
		"following": map[string]any{"mode": "Community"},
		"MyNetwork": map[string]any{"mode": "MyNetwork"},
		"everyone":  nil,
		"":          nil,
	}
	for setting, want := range cases {
		fake := &altClient{status: http.StatusOK, body: createdTweetReply}
		if _, err := altXClient(fake).PostTweet(TweetRequest{Text: "hi", ReplySettings: setting}); err != nil {
			t.Fatalf("PostTweet(%q): %v", setting, err)
		}
		_, vars := sentOp(t, fake)
		if got := vars["conversation_control"]; !reflect.DeepEqual(got, want) {
			t.Errorf("reply_settings %q sent conversation_control %v; want %v", setting, got, want)
		}
	}
	fake := &altClient{status: http.StatusOK, body: createdTweetReply}
	if _, err := altXClient(fake).PostTweet(TweetRequest{Text: "hi", ReplySettings: "bogus"}); !errors.Is(err, ErrBadInput) || len(fake.reqs) != 0 {
		t.Errorf("bogus reply_settings: error %v, %d requests; want ErrBadInput and none", err, len(fake.reqs))
	}
}
