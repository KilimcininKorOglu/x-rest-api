package xapi

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
)

// TestPostTweetInACommunity checks a community tweet carries the annotation
// the web client's composer adds (group 8, domain 31, the community id), with
// broadcast only when asked, and no conversation_control, because the
// composer turns reply controls off for a community.
func TestPostTweetInACommunity(t *testing.T) {
	cases := []struct {
		req       TweetRequest
		broadcast bool
	}{
		{TweetRequest{Text: "hi", CommunityID: "50"}, false},
		{TweetRequest{Text: "hi", CommunityID: "50", Broadcast: true}, true},
	}
	want := []any{map[string]any{"group_id": "8", "domain_id": "31", "entity_id": "50"}}
	for _, c := range cases {
		fake := &altClient{status: http.StatusOK, body: createdTweetReply}
		if _, err := altXClient(fake).PostTweet(c.req); err != nil {
			t.Fatalf("PostTweet(%+v): %v", c.req, err)
		}
		op, vars := sentOp(t, fake)
		if op != "CreateTweet" || !reflect.DeepEqual(vars["semantic_annotation_ids"], want) {
			t.Errorf("%s semantic_annotation_ids %v; want %v", op, vars["semantic_annotation_ids"], want)
		}
		if got, has := vars["broadcast"]; has != c.broadcast || (has && got != true) {
			t.Errorf("broadcast %v (present %v); want present %v", got, has, c.broadcast)
		}
		if _, has := vars["conversation_control"]; has {
			t.Errorf("conversation_control %v sent with a community", vars["conversation_control"])
		}
	}
}

// TestPostTweetOutsideACommunitySendsNoAnnotation checks a plain tweet keeps
// the empty annotation list and sends no broadcast.
func TestPostTweetOutsideACommunitySendsNoAnnotation(t *testing.T) {
	fake := &altClient{status: http.StatusOK, body: createdTweetReply}
	if _, err := altXClient(fake).PostTweet(TweetRequest{Text: "hi"}); err != nil {
		t.Fatalf("PostTweet: %v", err)
	}
	_, vars := sentOp(t, fake)
	if ids, ok := vars["semantic_annotation_ids"].([]any); !ok || len(ids) != 0 {
		t.Errorf("semantic_annotation_ids %v; want []", vars["semantic_annotation_ids"])
	}
	if _, has := vars["broadcast"]; has {
		t.Errorf("broadcast %v sent outside a community", vars["broadcast"])
	}
}

// TestCommunityRulesRefuseBeforeAnyRequest checks community fields the web
// client would not send are refused with ErrBadInput and no request.
func TestCommunityRulesRefuseBeforeAnyRequest(t *testing.T) {
	bad := map[string]TweetRequest{
		"broadcast alone":       {Text: "hi", Broadcast: true},
		"letters":               {Text: "hi", CommunityID: "abc"},
		"path":                  {Text: "hi", CommunityID: "50/../1"},
		"negative":              {Text: "hi", CommunityID: "-50"},
		"with reply settings":   {Text: "hi", CommunityID: "50", ReplySettings: "following"},
		"with everyone setting": {Text: "hi", CommunityID: "50", ReplySettings: "everyone"},
	}
	for label, req := range bad {
		fake := &altClient{status: http.StatusOK, body: createdTweetReply}
		if _, err := altXClient(fake).PostTweet(req); !errors.Is(err, ErrBadInput) || len(fake.reqs) != 0 {
			t.Errorf("%s: error %v, %d requests; want ErrBadInput and none", label, err, len(fake.reqs))
		}
	}
}

// TestUnknownCommunityIsNotFound checks x.com's reply for a community it does
// not know (HTTP 200, code 441, no data; measured live) is ErrNotFound, and a
// non-member's 403 code 440 stays a 403 upstream error.
func TestUnknownCommunityIsNotFound(t *testing.T) {
	unknown := &altClient{status: http.StatusOK, body: `{"errors":[{"message":"BadRequest: Community does not exist","code":441}],"data":{}}`}
	if _, err := altXClient(unknown).PostTweet(TweetRequest{Text: "hi", CommunityID: "1"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("code 441: error %v; want ErrNotFound", err)
	}
	refused := &altClient{status: http.StatusForbidden, body: `{"errors":[{"message":"Authorization: User is not authorized to post to this community","code":440}]}`}
	_, err := altXClient(refused).PostTweet(TweetRequest{Text: "hi", CommunityID: "50"})
	if up, ok := errors.AsType[*UpstreamError](err); !ok || up.Status != http.StatusForbidden || up.Code != 440 {
		t.Errorf("code 440: error %v; want a 403 UpstreamError with code 440", err)
	}
}
