//go:build live

package xapi

import (
	"testing"
)

// TestLiveMediaTags posts one photo that tags the account itself and
// elonmusk, who does not allow tags, reads the tags back and deletes the
// tweet. x.com keeps only the account's own tag and reports no error for the
// dropped one. It posts one tweet, because repeated posts trip x.com's
// automation error 226. Run with:
//
//	go test -tags live -run TestLiveMediaTags -count=1 -v ./internal/xapi/
func TestLiveMediaTags(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	meID, otherID := liveTagIDs(t, c)
	id, err := c.UploadMedia(makePNG(t), "image/png")
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	tw, err := c.CreateTweet("", "", []string{id}, []string{meID, otherID}, "")
	if err != nil {
		t.Fatalf("CreateTweet: %v", err)
	}
	t.Cleanup(func() {
		if err := c.DeleteTweet(tw.RestID); err != nil {
			t.Errorf("DeleteTweet %s: %v", tw.RestID, err)
		}
	})
	tags := livePhotoTags(t, c, tw.RestID)
	if len(tags) != 1 || tags[0].UserID != meID || tags[0].ScreenName == "" {
		t.Errorf("read back tags %+v, want only the account %s with its handle", tags, meID)
	}
}

// liveTagIDs returns the user id of the account and of elonmusk.
func liveTagIDs(t *testing.T, c *XClient) (string, string) {
	t.Helper()
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	other, err := c.GetUser("elonmusk")
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	return me.RestID, other.RestID
}

// livePhotoTags reads the tweet back and returns the tags of its one photo.
func livePhotoTags(t *testing.T, c *XClient, id string) []MediaTag {
	t.Helper()
	got, err := c.TweetsByIDs([]string{id})
	if err != nil || len(got) != 1 || got[0].Media == nil || len(got[0].Media.Photos) != 1 {
		t.Fatalf("TweetsByIDs: %+v, %v; want the tweet with one photo", got, err)
	}
	return got[0].Media.Photos[0].Tags
}
