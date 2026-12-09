//go:build live

package xapi

import (
	"errors"
	"testing"
)

// TestLiveMediaAltText uploads an image, sets its alt text, posts it, reads
// the alt text back from the tweet and deletes the tweet. Unknown media and a
// blank text are refused. It posts one tweet, because repeated posts trip
// x.com's automation error 226. Run with:
//
//	go test -tags live -run TestLiveMediaAltText -count=1 -v ./internal/xapi/
func TestLiveMediaAltText(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	if err := c.SetAltText("1", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAltText(unknown media): %v, want ErrNotFound", err)
	}
	id, err := c.UploadMedia(makePNG(t), "image/png")
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	if err := c.SetAltText(id, " "); !errors.Is(err, ErrBadInput) {
		t.Errorf("SetAltText(blank): %v, want ErrBadInput", err)
	}
	const want = "A gray test square"
	if err := c.SetAltText(id, want); err != nil {
		t.Fatalf("SetAltText: %v", err)
	}
	tw, err := c.CreateTweet("", "", []string{id}, nil, "")
	if err != nil {
		t.Fatalf("CreateTweet: %v", err)
	}
	t.Cleanup(func() {
		if err := c.DeleteTweet(tw.RestID); err != nil {
			t.Errorf("DeleteTweet %s: %v", tw.RestID, err)
		}
	})
	if alt := liveAltText(t, c, tw.RestID); alt != want {
		t.Errorf("read back alt text %q, want %q", alt, want)
	}
}

// liveAltText reads the tweet back and returns the alt text of its one photo.
func liveAltText(t *testing.T, c *XClient, id string) string {
	t.Helper()
	got, err := c.TweetsByIDs([]string{id})
	if err != nil || len(got) != 1 || got[0].Media == nil || len(got[0].Media.Photos) != 1 {
		t.Fatalf("TweetsByIDs: %+v, %v; want the tweet with one photo", got, err)
	}
	return got[0].Media.Photos[0].AltText
}
