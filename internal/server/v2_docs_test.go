package server

import (
	"encoding/json"
	"testing"
)

// TestV2Spec asserts the hand-written v2 OpenAPI document is valid JSON, covers
// the expected read surface, and secures every operation with bearerAuth.
func TestV2Spec(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(s.specV2, &doc); err != nil {
		t.Fatalf("v2 spec is not valid JSON: %v", err)
	}
	if doc["openapi"] != "3.0.3" {
		t.Errorf("openapi version = %v, want 3.0.3", doc["openapi"])
	}
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatalf("paths missing or wrong type: %T", doc["paths"])
	}
	want := []string{
		"/2/users/by/username/{username}",
		"/2/users/me",
		"/2/users/{id}",
		"/2/users",
		"/2/users/by",
		"/2/users/{id}/tweets",
		"/2/tweets/{id}",
		"/2/tweets",
		"/2/tweets/search/recent",
		"/2/users/{id}/likes",
		"/2/users/{id}/likes/{tweet_id}",
		"/2/users/{id}/retweets",
		"/2/users/{id}/retweets/{source_tweet_id}",
		"/2/users/{id}/following",
		"/2/users/{id}/following/{target_id}",
		"/2/tweets/{id}/retweeted_by",
		"/2/tweets/{id}/liking_users",
		"/2/tweets/{id}/quote_tweets",
		"/2/tweets/{id}/hidden",
		"/2/users/{id}/mentions",
		"/2/users/{id}/liked_tweets",
		"/2/users/{id}/followers",
		"/2/users/{id}/timelines/reverse_chronological",
		"/2/users/{id}/bookmarks",
		"/2/users/{id}/bookmarks/{tweet_id}",
		"/2/users/{id}/muting",
		"/2/users/{id}/muting/{target_id}",
		"/2/lists",
		"/2/lists/{id}",
		"/2/lists/{id}/tweets",
		"/2/lists/{id}/members",
		"/2/lists/{id}/members/{user_id}",
		"/2/dm_events",
		"/2/dm_conversations/{id}/messages",
		"/2/spaces/{id}",
		"/2/users/{id}/blocking",
		"/2/users/{id}/blocking/{target_id}",
	}
	if len(paths) != len(want) {
		t.Errorf("path count = %d, want %d", len(paths), len(want))
	}
	for _, p := range want {
		if _, ok := paths[p]; !ok {
			t.Errorf("missing path %q", p)
		}
	}
	assertV2Secured(t, paths)
	assertV2FieldParams(t, paths)
	assertDescription(t, doc, "Authorization: Bearer", "{data, includes, meta, errors}", "reads and writes")
}

// v2SelectionParams are the field-selection parameters of the X API v2 surface,
// each of which apiv2.ParseSelection reads from every /2 read.
var v2SelectionParams = []string{
	"tweet.fields", "user.fields", "media.fields", "poll.fields",
	"place.fields", "list.fields", "space.fields", "expansions",
}

// assertV2FieldParams checks every GET operation documents every selection
// parameter the server accepts, so a client reading the spec finds them all.
func assertV2FieldParams(t *testing.T, paths map[string]any) {
	t.Helper()
	for name, item := range paths {
		get, ok := item.(map[string]any)["get"].(map[string]any)
		if !ok {
			continue
		}
		have := map[string]bool{}
		params, ok := get["parameters"].([]any)
		if !ok {
			t.Errorf("GET %s: parameters missing or wrong type: %T", name, get["parameters"])
			continue
		}
		for _, p := range params {
			have[p.(map[string]any)["name"].(string)] = true
		}
		for _, want := range v2SelectionParams {
			if !have[want] {
				t.Errorf("GET %s: parameter %q not documented", name, want)
			}
		}
	}
}

// assertV2Secured checks that every operation on every path carries a bearerAuth
// security requirement.
func assertV2Secured(t *testing.T, paths map[string]any) {
	t.Helper()
	for name, item := range paths {
		ops, ok := item.(map[string]any)
		if !ok || len(ops) == 0 {
			t.Errorf("path %q has no operations", name)
			continue
		}
		for method, op := range ops {
			sec, ok := op.(map[string]any)["security"].([]any)
			if !ok || len(sec) == 0 {
				t.Errorf("path %q %s is not secured", name, method)
			}
		}
	}
}
