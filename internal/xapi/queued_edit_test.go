package xapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"reflect"
	"testing"
)

// sentOp returns the op name and variables of the one request a fake got.
func sentOp(t *testing.T, fake *altClient) (string, map[string]any) {
	t.Helper()
	if len(fake.bodies) != 1 {
		t.Fatalf("%d requests, want 1", len(fake.bodies))
	}
	var body struct {
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(fake.bodies[0]), &body); err != nil {
		t.Fatalf("request body %s: %v", fake.bodies[0], err)
	}
	return path.Base(fake.reqs[0].URL.Path), body.Variables
}

// composerRequest is the post_tweet_request the web client's draft and
// scheduled composers send for a text-only tweet, as JSON decodes it.
func composerRequest(text string) map[string]any {
	return map[string]any{
		"auto_populate_reply_metadata": false,
		"exclude_reply_user_ids":       []any{},
		"media_ids":                    []any{},
		"status":                       text,
		"thread_tweets":                []any{},
	}
}

// TestQueuedEditsSendTheComposerRequest checks the two edits send the
// variables of the web client's editDraftTweet and editScheduledTweet: the id,
// the whole post_tweet_request, and for a scheduled tweet the send time.
func TestQueuedEditsSendTheComposerRequest(t *testing.T) {
	draft := &altClient{status: http.StatusOK, body: `{"data":{"drafttweet_put":"Done"}}`}
	if err := altXClient(draft).EditDraftTweet("40", "new text"); err != nil {
		t.Fatalf("EditDraftTweet: %v", err)
	}
	op, vars := sentOp(t, draft)
	want := map[string]any{"draft_tweet_id": "40", "post_tweet_request": composerRequest("new text")}
	if op != "EditDraftTweet" || !reflect.DeepEqual(vars, want) {
		t.Errorf("draft edit sent %s %v, want EditDraftTweet %v", op, vars, want)
	}

	sched := &altClient{status: http.StatusOK, body: `{"data":{"scheduledtweet_put":"Done"}}`}
	if err := altXClient(sched).EditScheduledTweet("41", "later", 1800000000); err != nil {
		t.Fatalf("EditScheduledTweet: %v", err)
	}
	op, vars = sentOp(t, sched)
	want = map[string]any{"scheduled_tweet_id": "41", "post_tweet_request": composerRequest("later"), "execute_at": float64(1800000000)}
	if op != "EditScheduledTweet" || !reflect.DeepEqual(vars, want) {
		t.Errorf("scheduled edit sent %s %v, want EditScheduledTweet %v", op, vars, want)
	}
}

// TestQueuedEditsNeedDone checks an edit succeeds only on its own "Done"
// result, as the web client checks it, and that error 144 (the account has no
// such draft or scheduled tweet) is ErrNotFound.
func TestQueuedEditsNeedDone(t *testing.T) {
	edits := map[string]func(c *XClient) error{
		"draft":     func(c *XClient) error { return c.EditDraftTweet("40", "x") },
		"scheduled": func(c *XClient) error { return c.EditScheduledTweet("41", "x", 1800000000) },
	}
	for label, edit := range edits {
		for _, body := range []string{`{"data":{}}`, `{"data":{"drafttweet_put":"Failed","scheduledtweet_put":""}}`} {
			if err := edit(altXClient(&altClient{status: http.StatusOK, body: body})); err == nil {
				t.Errorf("%s with %s: no error, want a failure", label, body)
			}
		}
		missing := `{"errors":[{"code":144,"message":"_Missing: No status found with that ID."}]}`
		if err := edit(altXClient(&altClient{status: http.StatusOK, body: missing})); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s with error 144: %v, want ErrNotFound", label, err)
		}
	}
}
