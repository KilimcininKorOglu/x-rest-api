package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// noteNode is a note node in the shape BirdwatchFetchOneNote and the
// contributor notes slice send (measured live, values made synthetic): the body
// under data_v1, the tweet under tweet_results.
func noteNode(id, tweetID string) string {
	return `{"rest_id":"` + id + `","rating_status":"CurrentlyRatedHelpful","created_at":1700000000000,` +
		`"birdwatch_profile":{"alias":"calm-blue-heron"},"tweet_results":{"result":{"rest_id":"` + tweetID + `"}},` +
		`"data_v1":{"classification":"MisinformedOrPotentiallyMisleading","misleading_tags":["FactualError"],` +
		`"trustworthy_sources":true,"summary":{"text":"Example context"}}}`
}

// unknownNoteBody is x.com's reply for a note id it has no note under (measured
// on 1): 200, no errors, a stub with no data_v1.
const unknownNoteBody = `{"data":{"birdwatch_note_by_rest_id":{"appeal_status":"NotAppealed","can_appeal":false,` +
	`"rest_id":"1","show_matched_parent_note":true}}}`

// contributorBody is a BirdwatchFetchBirdwatchProfile reply for a contributor
// (measured live, values made synthetic).
const contributorBody = `{"data":{"birdwatch_profile_by_alias":{"alias":"calm-blue-heron","deleted_notes_count":1,` +
	`"has_notes":true,"is_api_contributor":false,"notes_count":{"awaiting_more_ratings":2,"currently_rated_helpful":3,` +
	`"currently_rated_not_helpful":4,"last_updated_at":1700000000001},"ratings_count":{"awaiting_more_ratings":5,` +
	`"last_updated_at":1700000000002,"rated_after_decision":6,"successful":{"helpful_count":7,"not_helpful_count":8,"total":15},` +
	`"unsuccessful":{"helpful_count":9,"not_helpful_count":10,"total":19}}}}}`

// unknownAliasBody is x.com's reply for an alias it has no contributor under,
// on both the profile and the notes slice op: the alias echoed back, nothing else.
const unknownAliasBody = `{"data":{"birdwatch_profile_by_alias":{"alias":"no-such-alias"}}}`

// noNotesBody is the notes slice reply for a contributor who wrote no notes:
// the alias and a suggestion slice, no notes_slice.
const noNotesBody = `{"data":{"birdwatch_profile_by_alias":{"alias":"calm-blue-heron",` +
	`"suggestion_overviews_slice":{"items":[],"slice_info":{}}}}}`

// notesTimelineBody is a BirdwatchFetchGlobalTimeline reply reduced to the
// measured shape: a header prompt, then one module per tweet holding the tweet
// and a footer label.
const notesTimelineBody = `{"data":{"viewer":{"birdwatch_home_page":{"body":{"__typename":"SegmentedTimelines",` +
	`"initialTimeline":{"id":"rated_helpful","labelText":"Rated helpful","timeline":{"timeline":{"instructions":[` +
	`{"type":"TimelineAddEntries","entries":[` +
	`{"entryId":"header-0","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineMessagePrompt"}}},` +
	`{"entryId":"tweet-31","content":{"entryType":"TimelineTimelineModule","items":[` +
	`{"entryId":"tweet-31-module","item":{"itemContent":{"itemType":"TimelineTweet","tweet_results":{"result":{"__typename":"Tweet","rest_id":"31",` +
	`"core":{"user_results":{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"Alice"},"legacy":{}}}},` +
	`"legacy":{"full_text":"Example post","id_str":"31","user_id_str":"12","conversation_id_str":"31"}}}}}},` +
	`{"entryId":"tweet-31-module-footer","item":{"itemContent":{"itemType":"TimelineLabel","text":"Example label"}}}]}}]},` +
	`{"type":"TimelineTerminateTimeline","direction":"Bottom"}]}}},` +
	`"timelines":[{"id":"rated_helpful","labelText":"Rated helpful"},{"id":"new","labelText":"New"}]}}}}}`

// publicDataBody is a BirdwatchFetchPublicData reply in the measured shape: the
// zip parts come in no fixed order.
const publicDataBody = `{"data":{"birdwatch_latest_public_data_file_bundle":{` +
	`"notes":{"created_at":1700000000000,"urls":["https://example.com/notes-00001.zip","https://example.com/notes-00000.zip"]},` +
	`"ratings":{"created_at":1700000000000,"urls":["https://example.com/ratings-00000.zip"]},` +
	`"note_status_history":{"created_at":1700000000000,"urls":["https://example.com/noteStatusHistory-00000.zip"]},` +
	`"user_enrollment":{"created_at":1700000000000,"urls":["https://example.com/userEnrollment-00000.zip"]}}}}`

// serveNotes sends url to the route at pattern taken from v1Routes, with no
// X-Account, so the read rotates: only a rotating read locks an account on an
// upstream 404.
func serveNotes(t *testing.T, rec *opRecorder, pattern, url string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Method == http.MethodGet && rt.Path == pattern {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, s
}

// decodeData decodes the data field of a 200 reply into out.
func decodeData(t *testing.T, w *httptest.ResponseRecorder, out any) {
	t.Helper()
	env := struct {
		Data any `json:"data"`
	}{Data: out}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
}

// TestCommunityNoteRoute checks the note route reads BirdwatchFetchOneNote with
// the note_id the x.com client sends and returns the note with its tweet id.
func TestCommunityNoteRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: `{"data":{"birdwatch_note_by_rest_id":` + noteNode("40", "31") + `}}`}
	w, _ := serveNotes(t, rec, "/v1/community-notes/{noteId}", "/v1/community-notes/40")
	if len(rec.ops) != 1 || rec.ops[0] != "BirdwatchFetchOneNote" || rec.vars[0]["note_id"] != "40" {
		t.Fatalf("ops %v vars %v; want one BirdwatchFetchOneNote call with note_id 40", rec.ops, rec.vars)
	}
	var n xapi.CommunityNoteEntry
	decodeData(t, w, &n)
	got := fmt.Sprintf("%s|%s|%s|%s|%s", n.RestID, n.TweetID, n.Text, n.RatingStatus, n.AuthorAlias)
	if want := "40|31|Example context|CurrentlyRatedHelpful|calm-blue-heron"; got != want {
		t.Errorf("note = %s; want %s", got, want)
	}
}

// TestCommunityNoteUnknownID checks an id x.com has no note under is a 404 with
// the account left enabled and unlocked, while the raw reply stays x.com's 200.
func TestCommunityNoteUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownNoteBody}
	w, s := serveNotes(t, rec, "/v1/community-notes/{noteId}", "/v1/community-notes/1")
	if w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "/v1/community-notes/1")
	if w, _ := serveNotes(t, rec, "/v1/community-notes/{noteId}", "/v1/community-notes/1", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}

// TestCommunityNoteRefusesNonNumericID checks a note id that is not a number is
// a 400 sent before any x.com call: x.com fails such an id inside its resolver.
func TestCommunityNoteRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"abc", "12a", "99999999999999999999"} {
		rec := &opRecorder{t: t}
		w, s := serveNotes(t, rec, "/v1/community-notes/{noteId}", "/v1/community-notes/"+id)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("id %q: status %d, ops %v; want 400 and no x.com call", id, w.Code, rec.ops)
		}
		assertAccountUntouched(t, s)
	}
}

// TestNoteContributorRoute checks the profile route sends the alias and maps
// every count from where the measured reply carries it.
func TestNoteContributorRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: contributorBody}
	w, _ := serveNotes(t, rec, "/v1/community-notes/contributors/{alias}", "/v1/community-notes/contributors/calm-blue-heron")
	if len(rec.ops) != 1 || rec.ops[0] != "BirdwatchFetchBirdwatchProfile" || rec.vars[0]["alias"] != "calm-blue-heron" {
		t.Fatalf("ops %v vars %v; want one BirdwatchFetchBirdwatchProfile call with the alias", rec.ops, rec.vars)
	}
	var p xapi.NoteContributor
	decodeData(t, w, &p)
	got := fmt.Sprintf("%s|%v|%d|%d|%d|%d|%d|%d|%d|%+v|%+v|%d", p.Alias, p.HasNotes, p.DeletedNotes,
		p.Notes.AwaitingMoreRatings, p.Notes.RatedHelpful, p.Notes.RatedNotHelpful,
		p.Ratings.AwaitingMoreRatings, p.Ratings.RatedAfterDecision, p.Notes.LastUpdatedAt,
		p.Ratings.Successful, p.Ratings.Unsuccessful, p.Ratings.LastUpdatedAt)
	want := "calm-blue-heron|true|1|2|3|4|5|6|1700000000001|{Helpful:7 NotHelpful:8 Total:15}|" +
		"{Helpful:9 NotHelpful:10 Total:19}|1700000000002"
	if got != want {
		t.Errorf("profile = %s; want %s", got, want)
	}
}

// TestNoteContributorUnknownAlias checks an alias x.com echoes back with no
// other field is a 404 that leaves the account untouched; raw stays 200.
func TestNoteContributorUnknownAlias(t *testing.T) {
	const pattern = "/v1/community-notes/contributors/{alias}"
	rec := &opRecorder{t: t, body: unknownAliasBody}
	w, s := serveNotes(t, rec, pattern, "/v1/community-notes/contributors/no-such-alias")
	if w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "/v1/community-notes/contributors/no-such-alias")
	if w, _ := serveNotes(t, rec, pattern, "/v1/community-notes/contributors/no-such-alias", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}

// TestContributorNotesRoute checks the notes route sends the alias and returns
// each note with its tweet id, and an empty cursor on the slice's last page.
func TestContributorNotesRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: `{"data":{"birdwatch_profile_by_alias":{"alias":"calm-blue-heron","notes_slice":{"notes":[` +
		noteNode("40", "31") + `,` + noteNode("41", "32") + `],"slice_info":{}}}}}`}
	w, _ := serveNotes(t, rec, "/v1/community-notes/contributors/{alias}/notes", "/v1/community-notes/contributors/calm-blue-heron/notes")
	if len(rec.ops) != 1 || rec.ops[0] != "BirdwatchFetchContributorNotesSlice" || rec.vars[0]["alias"] != "calm-blue-heron" {
		t.Fatalf("ops %v vars %v; want one BirdwatchFetchContributorNotesSlice call with the alias", rec.ops, rec.vars)
	}
	var notes []xapi.CommunityNoteEntry
	decodeData(t, w, &notes)
	var got []string
	for _, n := range notes {
		got = append(got, n.RestID+"@"+n.TweetID)
	}
	if !slices.Equal(got, []string{"40@31", "41@32"}) {
		t.Errorf("notes = %v; want [40@31 41@32]", got)
	}
	var env struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.NextCursor != "" {
		t.Errorf("next_cursor %q (decode: %v); want none on the slice's last page", env.NextCursor, err)
	}
}

// TestContributorNotesNone checks a contributor who wrote no notes gets an
// empty list, not a 404: the reply names the contributor but has no notes_slice.
func TestContributorNotesNone(t *testing.T) {
	rec := &opRecorder{t: t, body: noNotesBody}
	w, _ := serveNotes(t, rec, "/v1/community-notes/contributors/{alias}/notes", "/v1/community-notes/contributors/calm-blue-heron/notes")
	var notes []xapi.CommunityNoteEntry
	decodeData(t, w, &notes)
	if len(notes) != 0 {
		t.Errorf("notes = %v; want none", notes)
	}
}

// TestContributorNotesUnknownAlias checks an unknown alias is a 404 on the notes
// route too, with the account untouched.
func TestContributorNotesUnknownAlias(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownAliasBody}
	w, s := serveNotes(t, rec, "/v1/community-notes/contributors/{alias}/notes", "/v1/community-notes/contributors/no-such-alias/notes")
	if w.Code != http.StatusNotFound {
		t.Errorf("status %d body %s; want 404", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "/v1/community-notes/contributors/no-such-alias/notes")
}

// TestNotesTimelineRoute checks the timeline route returns the tweets of the
// home page's first segment and skips its header and footer items.
func TestNotesTimelineRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: notesTimelineBody}
	w, _ := serveNotes(t, rec, "/v1/community-notes/timeline", "/v1/community-notes/timeline")
	if len(rec.ops) != 1 || rec.ops[0] != "BirdwatchFetchGlobalTimeline" {
		t.Fatalf("ops %v; want one BirdwatchFetchGlobalTimeline call", rec.ops)
	}
	var tweets []xapi.Tweet
	decodeData(t, w, &tweets)
	if len(tweets) != 1 || tweets[0].RestID != "31" || tweets[0].Text != "Example post" {
		t.Errorf("tweets = %+v; want tweet 31 only", tweets)
	}
}

// TestNotesPublicDataRoute checks every file set is mapped and its zip parts
// come back sorted by name.
func TestNotesPublicDataRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: publicDataBody}
	w, _ := serveNotes(t, rec, "/v1/community-notes/public-data", "/v1/community-notes/public-data")
	var d xapi.NotesPublicData
	decodeData(t, w, &d)
	if want := []string{"https://example.com/notes-00000.zip", "https://example.com/notes-00001.zip"}; !slices.Equal(d.Notes.URLs, want) {
		t.Errorf("notes urls = %v; want %v", d.Notes.URLs, want)
	}
	got := fmt.Sprintf("%d|%v|%v|%v", d.Notes.CreatedAt, d.Ratings.URLs, d.NoteStatusHistory.URLs, d.UserEnrollment.URLs)
	want := "1700000000000|[https://example.com/ratings-00000.zip]|[https://example.com/noteStatusHistory-00000.zip]|" +
		"[https://example.com/userEnrollment-00000.zip]"
	if got != want {
		t.Errorf("public data = %s; want %s", got, want)
	}
}
