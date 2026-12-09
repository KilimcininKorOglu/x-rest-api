//go:build live

package xapi

import (
	"errors"
	"strings"
	"testing"
)

// TestLiveCommunityNotes reads the Community Notes surface end to end: the
// public data links, the home timeline, then a note from one of its tweets,
// that note's author and the author's notes, and the unknown-id answers.
func TestLiveCommunityNotes(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	checkLivePublicData(t, c)
	tweets, err := c.NotesTimeline()
	if err != nil || len(tweets) == 0 {
		t.Fatalf("NotesTimeline: %d tweets, err %v; want tweets", len(tweets), err)
	}
	note := liveTimelineNote(t, c, tweets)
	got, err := c.CommunityNote(note.RestID)
	if err != nil || got == nil || got.TweetID == "" || got.Text == "" || got.AuthorAlias != note.AuthorAlias {
		t.Fatalf("CommunityNote(%s): %+v, err %v; want the note with its tweet, text and author", note.RestID, got, err)
	}
	checkLiveContributor(t, c, note.AuthorAlias)
	checkLiveUnknownNotes(t, c)
}

// checkLivePublicData asserts every file set has a build time and zip links.
func checkLivePublicData(t *testing.T, c *XClient) {
	t.Helper()
	d, err := c.NotesPublicData()
	if err != nil {
		t.Fatalf("NotesPublicData: %v", err)
	}
	for name, f := range map[string]NotesDataFiles{"notes": d.Notes, "ratings": d.Ratings,
		"note_status_history": d.NoteStatusHistory, "user_enrollment": d.UserEnrollment} {
		if f.CreatedAt == 0 || len(f.URLs) == 0 || !strings.HasSuffix(f.URLs[0], ".zip") {
			t.Errorf("%s: %+v; want a build time and zip links", name, f)
		}
	}
}

// liveTimelineNote returns a note with an author from the notes of the
// timeline's tweets.
func liveTimelineNote(t *testing.T, c *XClient, tweets []Tweet) CommunityNoteEntry {
	t.Helper()
	for _, tw := range tweets {
		n, err := c.TweetNotes(tw.RestID)
		if err != nil {
			t.Fatalf("TweetNotes(%s): %v", tw.RestID, err)
		}
		for _, e := range append(n.Misleading, n.NotMisleading...) {
			if e.AuthorAlias != "" {
				return e
			}
		}
	}
	t.Skip("no timeline tweet has a note with an author alias")
	return CommunityNoteEntry{}
}

// checkLiveContributor asserts the author's profile and notes read back.
func checkLiveContributor(t *testing.T, c *XClient, alias string) {
	t.Helper()
	p, err := c.NoteContributor(alias)
	if err != nil || p == nil || p.Alias != alias {
		t.Fatalf("NoteContributor(%s): %+v, err %v; want the profile", alias, p, err)
	}
	notes, _, err := c.ContributorNotes(alias, 1, "")
	if err != nil {
		t.Fatalf("ContributorNotes(%s): %v", alias, err)
	}
	for _, n := range notes {
		if n.RestID == "" || n.TweetID == "" {
			t.Errorf("ContributorNotes(%s): note %+v lacks its id or tweet", alias, n)
		}
	}
}

// checkLiveUnknownNotes asserts the unknown note id and alias answers: no note,
// no profile, ErrNotFound on the notes slice.
func checkLiveUnknownNotes(t *testing.T, c *XClient) {
	t.Helper()
	if n, err := c.CommunityNote("1"); err != nil || n != nil {
		t.Errorf("CommunityNote(1): %+v, err %v; want nil, nil", n, err)
	}
	const alias = "zzqqxx-no-such-alias"
	if p, err := c.NoteContributor(alias); err != nil || p != nil {
		t.Errorf("NoteContributor(%s): %+v, err %v; want nil, nil", alias, p, err)
	}
	if _, _, err := c.ContributorNotes(alias, 1, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("ContributorNotes(%s): err %v; want ErrNotFound", alias, err)
	}
}
