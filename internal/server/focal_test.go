package server

import (
	"errors"
	"testing"

	"x-rest-api/internal/xapi"
)

// TestFocalErr checks /v1/tweets/{tweetId} answers 404 when the page holds no
// readable focal tweet: with x.com's tombstone sentence for a withheld tweet,
// with "not found" for a deleted or unknown id, and no error for a tweet.
func TestFocalErr(t *testing.T) {
	const sentence = "You’re unable to view this post because this account owner limits who can view their posts."
	cases := []struct {
		name     string
		tweet    *xapi.Tweet
		notFound bool
		text     string
	}{
		{"missing", nil, true, "not found"},
		{"withheld", &xapi.Tweet{RestID: "2", Tombstone: sentence}, true, sentence},
		{"readable", &xapi.Tweet{RestID: "3", Text: "t"}, false, ""},
	}
	for _, tc := range cases {
		err := focalErr(&xapi.TweetThread{Tweet: tc.tweet})
		if errors.Is(err, errNotFound) != tc.notFound || (err == nil) == tc.notFound {
			t.Errorf("%s: err = %v, want not found %v", tc.name, err, tc.notFound)
			continue
		}
		if tc.notFound && notFoundText(err) != tc.text {
			t.Errorf("%s: message = %q, want %q", tc.name, notFoundText(err), tc.text)
		}
	}
}

// TestFocalNotFound checks /thread and /replies turn a missing focal tweet into
// the same 404 as /v1/tweets/{tweetId} and pass every other error on unchanged.
func TestFocalNotFound(t *testing.T) {
	const sentence = "This post was deleted by the post author."
	if err := focalNotFound(&xapi.FocalError{ID: "2", Reason: sentence}); !errors.Is(err, errNotFound) || notFoundText(err) != sentence {
		t.Errorf("withheld: %v, want 404 with %q", err, sentence)
	}
	if err := focalNotFound(&xapi.FocalError{ID: "9"}); !errors.Is(err, errNotFound) || notFoundText(err) != "not found" {
		t.Errorf("missing: %v, want 404 not found", err)
	}
	other := errors.New("upstream down")
	if err := focalNotFound(other); err != other {
		t.Errorf("other error = %v, want it unchanged", err)
	}
	if err := focalNotFound(nil); err != nil {
		t.Errorf("nil error = %v, want nil", err)
	}
}

// TestNotFoundText checks a bare errNotFound and an empty reason both give the
// plain "not found" message, so no other 404 changes its text.
func TestNotFoundText(t *testing.T) {
	for _, err := range []error{errNotFound, notFoundError{}} {
		if got := notFoundText(err); got != "not found" {
			t.Errorf("notFoundText(%#v) = %q, want %q", err, got, "not found")
		}
	}
}
