package server

import (
	"encoding/json"
	"testing"
)

// TestPathTag checks an operation is grouped by the first path segment after
// the API prefix, and that a path without one falls into "General" instead of
// producing an empty or panicking tag.
func TestPathTag(t *testing.T) {
	cases := map[string]string{
		"/v1/users/{handle}/tweets":         "Users",
		"/v1/tweets/{id}":                   "Tweets",
		"/v1/search":                        "Search",
		"/v1/dm/inbox":                      "Direct messages",
		"/2/dm_events":                      "Direct messages",
		"/2/dm_conversations/{id}/messages": "Direct messages",
		"/2/tweets/search/recent":           "Tweets",
		"":                                  "General",
		"/":                                 "General",
		"/v1":                               "General",
		"/v1/":                              "General",
	}
	for in, want := range cases {
		if got := pathTag(in); got != want {
			t.Errorf("pathTag(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSpecTagsByResource checks both served documents group operations by
// resource: no operation keeps the old catch-all tags, and sample operations
// sit in the group their path names.
func TestSpecTagsByResource(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	want := map[string]string{
		"get /v1/tweets/{id}":      "Tweets",
		"get /v1/dm/inbox":         "Direct messages",
		"post /v1/lists":           "Lists",
		"get /2/dm_events":         "Direct messages",
		"post /2/users/{id}/likes": "Users",
		"get /2/spaces/{id}":       "Spaces",
	}
	got := map[string]string{}
	for _, b := range [][]byte{s.spec, s.specV2} {
		collectTags(t, b, got)
	}
	for op, tag := range want {
		if got[op] != tag {
			t.Errorf("%s: tag = %q, want %q", op, got[op], tag)
		}
	}
	for op, tag := range got {
		if tag == "x" || tag == "x-api-v2" || tag == "" {
			t.Errorf("%s: catch-all or empty tag %q", op, tag)
		}
	}
}

// collectTags records the single tag of every operation in an OpenAPI
// document, keyed "method path".
func collectTags(t *testing.T, b []byte, out map[string]string) {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]struct {
			Tags []string `json:"tags"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("spec is not valid JSON: %v", err)
	}
	for path, ops := range doc.Paths {
		for method, op := range ops {
			if len(op.Tags) != 1 {
				t.Errorf("%s %s: tags = %v, want exactly one", method, path, op.Tags)
				continue
			}
			out[method+" "+path] = op.Tags[0]
		}
	}
}
