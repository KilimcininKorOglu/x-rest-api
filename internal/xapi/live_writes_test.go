//go:build live

package xapi

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// The write smokes exercise each write surface and immediately reverse it, so
// the account is left unchanged. Note tweets need X Premium and are expected to
// fail. Run them with:
//
//	go test -tags live -run TestLiveWrite -count=1 -v ./internal/xapi/

// liveWriteClient builds a client for the write smokes and a stamp that keeps
// each run's text unique.
func liveWriteClient(t *testing.T) (*XClient, int64) {
	t.Helper()
	acct := loadLiveAccount(t)
	return NewClientFor(newLiveSession(t, acct), acct), time.Now().UnixNano()
}

// createAndDelete posts a tweet and deletes it again, so the account is left
// unchanged whatever the outcome.
func createAndDelete(t *testing.T, c *XClient, label, text, replyTo, quoteOf string) {
	t.Helper()
	tw, err := c.CreateTweet(text, replyTo, nil, nil, quoteOf)
	if err != nil {
		t.Logf("  FAIL %-24s %v", label, err)
		return
	}
	t.Logf("  ok   %-24s rest_id=%s", label, tw.RestID)
	if err := c.DeleteTweet(tw.RestID); err != nil {
		t.Errorf("  cleanup DeleteTweet(%s): %v", tw.RestID, err)
	}
}

// TestLiveWriteTweets covers the plain, reply and quote forms of CreateTweet.
func TestLiveWriteTweets(t *testing.T) {
	c, stamp := liveWriteClient(t)
	createAndDelete(t, c, "CreateTweet", fmt.Sprintf("hello %d", stamp), "", "")
	createAndDelete(t, c, "CreateTweet(reply)", fmt.Sprintf("reply %d", stamp), "20", "")
	createAndDelete(t, c, "CreateTweet(quote)", fmt.Sprintf("quote %d", stamp), "", "20")
}

// TestLiveWriteFavorite likes a tweet and unlikes it again.
func TestLiveWriteFavorite(t *testing.T) {
	c, _ := liveWriteClient(t)
	if err := c.FavoriteTweet("20"); err != nil {
		t.Logf("  FAIL FavoriteTweet           %v", err)
		return
	}
	t.Log("  ok   FavoriteTweet")
	if err := c.UnfavoriteTweet("20"); err != nil {
		t.Errorf("  cleanup UnfavoriteTweet: %v", err)
	}
}

// TestLiveWriteListSubscribe subscribes to a public list the account does not
// follow, checks the list reports the account as a follower, then unsubscribes
// and checks it no longer does. A list the account already follows is left
// alone, so the test never removes a subscription it did not add.
func TestLiveWriteListSubscribe(t *testing.T) {
	c, _ := liveWriteClient(t)
	id := liveListIDs[len(liveListIDs)-1]
	before, err := c.ListInfo(id)
	if err != nil {
		t.Fatalf("ListInfo: %v", err)
	}
	if before == nil {
		t.Fatalf("ListInfo: list %s not found", id)
	}
	if before.IsFollowing {
		t.Skipf("account already follows list %s; not touching it", id)
	}
	if err := c.SubscribeList(id); err != nil {
		t.Fatalf("SubscribeList: %v", err)
	}
	unsubscribed := false
	t.Cleanup(func() {
		if !unsubscribed {
			if err := c.UnsubscribeList(id); err != nil {
				t.Errorf("cleanup UnsubscribeList(%s): %v", id, err)
			}
		}
	})
	assertListFollowing(t, c, id, true)
	if err := c.UnsubscribeList(id); err != nil {
		t.Fatalf("UnsubscribeList: %v", err)
	}
	unsubscribed = true
	assertListFollowing(t, c, id, false)
}

func assertListFollowing(t *testing.T, c *XClient, id string, want bool) {
	t.Helper()
	l, err := c.ListInfo(id)
	if err != nil {
		t.Fatalf("ListInfo: %v", err)
	}
	if l == nil {
		t.Fatalf("ListInfo: list %s not found", id)
	}
	if l.IsFollowing != want {
		t.Errorf("list %s following = %v, want %v", id, l.IsFollowing, want)
	}
}

// TestLiveWriteCommunityJoin joins an open community the account is not a
// member of, checks the community reports the account as a member, then leaves
// and checks it no longer does. A community the account already belongs to is
// left alone, so the test never removes a membership it did not add.
func TestLiveWriteCommunityJoin(t *testing.T) {
	c, _ := liveWriteClient(t)
	id := liveCommunityIDs[len(liveCommunityIDs)-1]
	if communityIsMember(t, c, id) {
		t.Skipf("account already belongs to community %s; not touching it", id)
	}
	if err := c.JoinCommunity(id); err != nil {
		t.Fatalf("JoinCommunity: %v", err)
	}
	left := false
	t.Cleanup(func() {
		if !left {
			if err := c.LeaveCommunity(id); err != nil {
				t.Errorf("cleanup LeaveCommunity(%s): %v", id, err)
			}
		}
	})
	if !communityIsMember(t, c, id) {
		t.Errorf("community %s is_member = false after JoinCommunity", id)
	}
	if err := c.LeaveCommunity(id); err != nil {
		t.Fatalf("LeaveCommunity: %v", err)
	}
	left = true
	if communityIsMember(t, c, id) {
		t.Errorf("community %s is_member = true after LeaveCommunity", id)
	}
}

// communityIsMember reads the account's role in community id: Member after a
// join, NonMember after a leave (measured live). Any other role fails the test,
// because a moderator or admin role is not one this test may change.
func communityIsMember(t *testing.T, c *XClient, id string) bool {
	t.Helper()
	cm, err := c.CommunityInfo(id)
	if err != nil {
		t.Fatalf("CommunityInfo: %v", err)
	}
	if cm == nil {
		t.Fatalf("CommunityInfo: community %s not found", id)
	}
	switch cm.Role {
	case "Member":
		return true
	case "NonMember":
		return false
	}
	t.Fatalf("community %s role = %q; want Member or NonMember", id, cm.Role)
	return false
}

// TestLiveWriteDraft saves a draft, checks the draft list holds it, edits its
// text and checks the list shows the new text, then deletes it and checks the
// list no longer holds it. A draft is never published, so this does not trip
// the automation check that repeated tweets do.
func TestLiveWriteDraft(t *testing.T) {
	c, stamp := liveWriteClient(t)
	id, err := c.CreateDraftTweet(fmt.Sprintf("draft %d", stamp))
	if err != nil {
		t.Fatalf("CreateDraftTweet: %v", err)
	}
	deleted := false
	t.Cleanup(func() {
		if !deleted {
			if err := c.DeleteDraftTweet(id); err != nil {
				t.Errorf("cleanup DeleteDraftTweet(%s): %v", id, err)
			}
		}
	})
	if _, ok := draftTexts(t, c)[id]; !ok {
		t.Errorf("draft %s missing from the draft list after CreateDraftTweet", id)
	}
	edited := fmt.Sprintf("edited draft %d", stamp)
	if err := c.EditDraftTweet(id, edited); err != nil {
		t.Errorf("EditDraftTweet: %v", err)
	} else if got := draftTexts(t, c)[id]; got != edited {
		t.Errorf("draft %s text %q after EditDraftTweet, want %q", id, got, edited)
	}
	if err := c.DeleteDraftTweet(id); err != nil {
		t.Fatalf("DeleteDraftTweet: %v", err)
	}
	deleted = true
	if _, ok := draftTexts(t, c)[id]; ok {
		t.Errorf("draft %s still in the draft list after DeleteDraftTweet", id)
	}
}

// draftTexts maps each saved draft's id to its text.
func draftTexts(t *testing.T, c *XClient) map[string]string {
	t.Helper()
	payload, err := c.DraftTweets()
	if err != nil {
		t.Fatalf("DraftTweets: %v", err)
	}
	return queuedTexts(dig(payload, "data", "viewer", "draft_list", "response_data"))
}

// queuedTexts maps the id of each item of a draft or scheduled list to the
// text of its tweet_create_request.
func queuedTexts(list any) map[string]string {
	texts := map[string]string{}
	for _, item := range asSlice(list) {
		m := asMap(item)
		texts[asString(m["rest_id"])] = asString(dig(m, "tweet_create_request", "status"))
	}
	return texts
}

// TestLiveWritePin pins one of the account's own tweets that is not pinned
// yet, checks the profile shows it pinned, then puts back the tweet pinned
// before (or unpins when there was none), so the profile is left as it was. It
// pins an existing tweet, because creating one per run trips x.com's automation
// check (error 226).
func TestLiveWritePin(t *testing.T) {
	c, _ := liveWriteClient(t)
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	before := me.PinnedTweetIDs
	target := unpinnedOwnTweet(t, c, me.ScreenName, before)
	defer restorePin(t, c, before, target)
	if err := c.PinTweet(target); err != nil {
		t.Fatalf("PinTweet: %v", err)
	}
	after, err := c.Me()
	if err != nil {
		t.Fatalf("Me after pin: %v", err)
	}
	if len(after.PinnedTweetIDs) == 0 || after.PinnedTweetIDs[0] != target {
		t.Errorf("pinned = %v after PinTweet, want [%s]", after.PinnedTweetIDs, target)
	}
}

// unpinnedOwnTweet returns an own tweet that is not the current pin; it skips
// the test when the account has none.
func unpinnedOwnTweet(t *testing.T, c *XClient, handle string, pinned []string) string {
	t.Helper()
	tweets, _, err := c.UserTweets(handle, 20, "")
	if err != nil {
		t.Fatalf("UserTweets: %v", err)
	}
	for _, tw := range tweets {
		if tw.UserScreenName == handle && !tw.IsRetweet && !slices.Contains(pinned, tw.RestID) {
			return tw.RestID
		}
	}
	t.Skip("account has no own tweet to pin")
	return ""
}

// restorePin puts the profile pin back to before: the old tweet is pinned
// again, or the test tweet is unpinned when nothing was pinned.
func restorePin(t *testing.T, c *XClient, before []string, testTweet string) {
	t.Helper()
	if len(before) > 0 {
		if err := c.PinTweet(before[0]); err != nil {
			t.Errorf("cleanup PinTweet(%s): %v", before[0], err)
		}
		return
	}
	if err := c.UnpinTweet(testTweet); err != nil {
		t.Errorf("cleanup UnpinTweet(%s): %v", testTweet, err)
	}
}

// TestLiveWriteReplySettings limits who can reply to one of the account's own
// tweets, reads the limit back, and puts back the setting the tweet had. It
// uses an existing tweet, because creating one per run trips x.com's
// automation check (error 226).
func TestLiveWriteReplySettings(t *testing.T) {
	c, _ := liveWriteClient(t)
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	target := unpinnedOwnTweet(t, c, me.ScreenName, nil)
	before := replySettingOf(t, c, target)
	defer func() {
		if err := c.SetReplySettings(target, before); err != nil {
			t.Errorf("cleanup SetReplySettings(%s, %s): %v", target, before, err)
		}
		if got := replySettingOf(t, c, target); got != before {
			t.Errorf("reply_settings after cleanup = %q, want %q", got, before)
		}
	}()
	for _, s := range []string{"mentionedUsers", "following", "everyone"} {
		if err := c.SetReplySettings(target, s); err != nil {
			t.Fatalf("SetReplySettings(%s): %v", s, err)
		}
		if got := replySettingOf(t, c, target); got != s {
			t.Errorf("reply_settings after setting %q = %q", s, got)
		}
	}
}

// replySettingOf reads a tweet's reply_settings value.
func replySettingOf(t *testing.T, c *XClient, id string) string {
	t.Helper()
	tw, err := c.GetTweetResult(id)
	if err != nil {
		t.Fatalf("GetTweetResult(%s): %v", id, err)
	}
	return tw.ReplySettings
}

// TestLiveWriteScheduled schedules a tweet far enough ahead to cancel it again,
// and edits its text and send time in between.
func TestLiveWriteScheduled(t *testing.T) {
	c, stamp := liveWriteClient(t)
	m, err := c.ScheduleTweet(fmt.Sprintf("later %d", stamp), time.Now().Add(48*time.Hour).Unix())
	if err != nil {
		t.Logf("  FAIL ScheduleTweet           %v", err)
		return
	}
	id := digScheduledID(m)
	t.Logf("  ok   ScheduleTweet           id=%s", id)
	if id == "" {
		t.Error("ScheduleTweet returned no id, so the scheduled tweet cannot be cancelled")
		return
	}
	defer func() {
		if err := c.DeleteScheduledTweet(id); err != nil {
			t.Errorf("  cleanup DeleteScheduledTweet: %v", err)
		}
	}()
	checkScheduledEdit(t, c, id, fmt.Sprintf("edited later %d", stamp), time.Now().Add(72*time.Hour).Unix())
}

// checkScheduledEdit edits a scheduled tweet and checks the scheduled list
// shows the new text and send time (the list gives it in milliseconds).
func checkScheduledEdit(t *testing.T, c *XClient, id, text string, at int64) {
	t.Helper()
	if err := c.EditScheduledTweet(id, text, at); err != nil {
		t.Errorf("EditScheduledTweet: %v", err)
		return
	}
	payload, err := c.ScheduledTweets()
	if err != nil {
		t.Fatalf("ScheduledTweets: %v", err)
	}
	list := dig(payload, "data", "viewer", "scheduled_tweet_list")
	if got := queuedTexts(list)[id]; got != text {
		t.Errorf("scheduled %s text %q after EditScheduledTweet, want %q", id, got, text)
	}
	for _, item := range asSlice(list) {
		if m := asMap(item); asString(m["rest_id"]) == id && asInt64(dig(m, "scheduling_info", "execute_at")) != at*1000 {
			t.Errorf("scheduled %s execute_at %v, want %d ms", id, dig(m, "scheduling_info", "execute_at"), at*1000)
		}
	}
}

// TestLiveWriteNoteTweet is expected to fail without X Premium. It deletes the
// note when the account can post one, so the write is still reversed.
func TestLiveWriteNoteTweet(t *testing.T) {
	c, stamp := liveWriteClient(t)
	tw, err := c.CreateNoteTweet(fmt.Sprintf("note %d", stamp), "")
	if err != nil {
		t.Logf("  note CreateNoteTweet needs Premium: %v", err)
		return
	}
	t.Logf("  ok   CreateNoteTweet (account has Premium) rest_id=%s", tw.RestID)
	if err := c.DeleteTweet(tw.RestID); err != nil {
		t.Errorf("  cleanup DeleteTweet(%s): %v", tw.RestID, err)
	}
}

// TestLiveWritePoll posts one tweet with a three-choice poll, checks the card
// x.com attached, and deletes the tweet. It posts a single tweet because
// repeated posts trip x.com's automation check (error 226).
func TestLiveWritePoll(t *testing.T) {
	c, stamp := liveWriteClient(t)
	choices := []string{"red", "green", "blue"}
	tw, err := c.PostTweet(TweetRequest{Text: fmt.Sprintf("poll %d", stamp), Poll: &PollRequest{Choices: choices, DurationMinutes: 60}})
	if err != nil {
		t.Fatalf("PostTweet with a poll: %v", err)
	}
	defer func() {
		if err := c.DeleteTweet(tw.RestID); err != nil {
			t.Errorf("cleanup DeleteTweet(%s): %v", tw.RestID, err)
		}
	}()
	if tw.Card == nil || tw.Card.Poll == nil {
		t.Fatalf("tweet %s card %+v; want a poll", tw.RestID, tw.Card)
	}
	p := tw.Card.Poll
	var labels []string
	for _, o := range p.Options {
		labels = append(labels, o.Label)
	}
	if !slices.Equal(labels, choices) || p.Finished || p.CardName != "poll3choice_text_only" {
		t.Errorf("poll %+v; want open poll3choice_text_only with choices %v", p, choices)
	}
}

// TestLiveWriteCommunityPost joins a community the account is not in, posts
// one tweet there and checks the tweet names the community, then deletes the
// tweet and leaves. It skips when the account already belongs to it.
func TestLiveWriteCommunityPost(t *testing.T) {
	c, stamp := liveWriteClient(t)
	id := liveCommunityIDs[len(liveCommunityIDs)-1]
	if communityIsMember(t, c, id) {
		t.Skipf("account already belongs to community %s; not touching it", id)
	}
	if err := c.JoinCommunity(id); err != nil {
		t.Fatalf("JoinCommunity: %v", err)
	}
	defer func() {
		if err := c.LeaveCommunity(id); err != nil {
			t.Errorf("cleanup LeaveCommunity(%s): %v", id, err)
		}
	}()
	tw, err := c.PostTweet(TweetRequest{Text: fmt.Sprintf("community %d", stamp), CommunityID: id})
	if err != nil {
		t.Fatalf("PostTweet in community %s: %v", id, err)
	}
	defer func() {
		if err := c.DeleteTweet(tw.RestID); err != nil {
			t.Errorf("cleanup DeleteTweet(%s): %v", tw.RestID, err)
		}
	}()
	if tw.CommunityID != id {
		t.Errorf("tweet %s community %q; want %s", tw.RestID, tw.CommunityID, id)
	}
}

// digScheduledID pulls the scheduled-tweet rest_id out of the raw response.
func digScheduledID(m map[string]any) string {
	return asString(dig(m, "data", "tweet", "rest_id"))
}
