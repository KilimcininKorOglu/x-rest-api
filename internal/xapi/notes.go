package xapi

// Community notes (Birdwatch). A tweet's parsed CommunityNote holds only the one
// note x.com decided to display. BirdwatchFetchNotes returns every note written
// on the tweet, including proposals still awaiting ratings, so a caller can see
// what was contested before anything reached the timeline.

import (
	"fmt"
	"slices"
)

// CommunityNote returns one note by id, with the id of the tweet it is written
// on. It returns nil, nil for an id x.com has no note under: x.com answers such
// an id with 200 and a stub that carries no data_v1.
func (c *XClient) CommunityNote(id string) (*CommunityNoteEntry, error) {
	payload, err := c.call("BirdwatchFetchOneNote", map[string]any{"note_id": id})
	if err != nil {
		return nil, err
	}
	m := asMap(dig(payload, "data", "birdwatch_note_by_rest_id"))
	if m == nil {
		return nil, replyErrorf("CommunityNote: %s", responseErr(payload))
	}
	if asMap(m["data_v1"]) == nil {
		return nil, nil
	}
	return parseNote(m), nil
}

// NoteContributor returns a Community Notes contributor's profile by alias. It
// returns nil, nil for an alias x.com has no contributor under: x.com echoes
// such an alias back with no other field. Aliases are case-sensitive.
func (c *XClient) NoteContributor(alias string) (*NoteContributor, error) {
	payload, err := c.call("BirdwatchFetchBirdwatchProfile", map[string]any{"alias": alias})
	if err != nil {
		return nil, err
	}
	m := asMap(dig(payload, "data", "birdwatch_profile_by_alias"))
	if m == nil {
		return nil, replyErrorf("NoteContributor: %s", responseErr(payload))
	}
	if !contributorKnown(m) {
		return nil, nil
	}
	nc, rc := asMap(m["notes_count"]), asMap(m["ratings_count"])
	return &NoteContributor{
		Alias:            asString(m["alias"]),
		HasNotes:         asBool(m["has_notes"]),
		IsAPIContributor: asBool(m["is_api_contributor"]),
		DeletedNotes:     asInt64(m["deleted_notes_count"]),
		Notes: NoteCounts{
			AwaitingMoreRatings: asInt64(nc["awaiting_more_ratings"]),
			RatedHelpful:        asInt64(nc["currently_rated_helpful"]),
			RatedNotHelpful:     asInt64(nc["currently_rated_not_helpful"]),
			LastUpdatedAt:       asInt64(nc["last_updated_at"]),
		},
		Ratings: NoteRatingCounts{
			AwaitingMoreRatings: asInt64(rc["awaiting_more_ratings"]),
			RatedAfterDecision:  asInt64(rc["rated_after_decision"]),
			Successful:          ratingOutcome(asMap(rc["successful"])),
			Unsuccessful:        ratingOutcome(asMap(rc["unsuccessful"])),
			LastUpdatedAt:       asInt64(rc["last_updated_at"]),
		},
	}, nil
}

func ratingOutcome(m map[string]any) NoteRatingOutcome {
	return NoteRatingOutcome{
		Helpful:    asInt64(m["helpful_count"]),
		NotHelpful: asInt64(m["not_helpful_count"]),
		Total:      asInt64(m["total"]),
	}
}

// contributorKnown reports that a birdwatch_profile_by_alias node is a real
// contributor: x.com answers an unknown alias with the alias alone, and a real
// one with more fields, even when it has written no notes.
func contributorKnown(m map[string]any) bool {
	for k := range m {
		if k != "alias" {
			return true
		}
	}
	return false
}

// ContributorNotes returns the notes a contributor wrote, newest first. A
// contributor with no notes gives an empty list; an alias x.com has no
// contributor under gives ErrNotFound.
func (c *XClient) ContributorNotes(alias string, count int, cursor string) ([]CommunityNoteEntry, string, error) {
	fetch := pageFetch(c, "BirdwatchFetchContributorNotesSlice", map[string]any{"alias": alias})
	known := func(cur string) (map[string]any, error) {
		payload, err := fetch(cur)
		if err != nil {
			return nil, err
		}
		if m := asMap(dig(payload, "data", "birdwatch_profile_by_alias")); m == nil || !contributorKnown(m) {
			return nil, fmt.Errorf("community notes contributor %q: %w", alias, ErrNotFound)
		}
		return payload, nil
	}
	return pageThrough(known, parseContributorNotes, noteKey, count, cursor, nil)
}

// parseContributorNotes maps the notes_slice of a contributor and returns its
// next cursor, "" on the last page.
func parseContributorNotes(payload map[string]any) ([]CommunityNoteEntry, string) {
	slice := asMap(dig(payload, "data", "birdwatch_profile_by_alias", "notes_slice"))
	return parseNoteList(slice["notes"]), asString(dig(slice, "slice_info", "next_cursor"))
}

func noteKey(n CommunityNoteEntry) string { return n.RestID }

// NotesTimeline returns the tweets of the Community Notes home page's first
// segment ("rated_helpful"): recent tweets with a note rated helpful. The other
// segment has its own timeline id, which this op does not serve.
func (c *XClient) NotesTimeline() ([]Tweet, error) {
	payload, err := c.call("BirdwatchFetchGlobalTimeline", map[string]any{})
	if err != nil {
		return nil, err
	}
	tl := asMap(dig(payload, "data", "viewer", "birdwatch_home_page", "body", "initialTimeline"))
	if tl == nil {
		return nil, replyErrorf("NotesTimeline: %s", responseErr(payload))
	}
	tweets, _ := parseTimelineTweets(tl)
	return tweets, nil
}

// NotesPublicData returns the download links of the latest Community Notes
// public data files.
func (c *XClient) NotesPublicData() (*NotesPublicData, error) {
	payload, err := c.call("BirdwatchFetchPublicData", map[string]any{})
	if err != nil {
		return nil, err
	}
	b := asMap(dig(payload, "data", "birdwatch_latest_public_data_file_bundle"))
	if b == nil {
		return nil, replyErrorf("NotesPublicData: %s", responseErr(payload))
	}
	return &NotesPublicData{
		Notes:             dataFiles(asMap(b["notes"])),
		Ratings:           dataFiles(asMap(b["ratings"])),
		NoteStatusHistory: dataFiles(asMap(b["note_status_history"])),
		UserEnrollment:    dataFiles(asMap(b["user_enrollment"])),
	}, nil
}

// dataFiles maps one file set; x.com lists the zip parts in no fixed order.
func dataFiles(m map[string]any) NotesDataFiles {
	urls := []string{}
	for _, u := range asSlice(m["urls"]) {
		if s := asString(u); s != "" {
			urls = append(urls, s)
		}
	}
	slices.Sort(urls)
	return NotesDataFiles{CreatedAt: asInt64(m["created_at"]), URLs: urls}
}

// TweetNotes returns every community note written on a tweet.
func (c *XClient) TweetNotes(tweetID string) (*CommunityNotes, error) {
	payload, err := c.call("BirdwatchFetchNotes", map[string]any{"tweet_id": tweetID})
	if err != nil {
		return nil, err
	}
	res := asMap(dig(payload, "data", "tweet_result_by_rest_id", "result"))
	if res == nil {
		return nil, replyErrorf("TweetNotes: %s", responseErr(payload))
	}
	return &CommunityNotes{
		TweetID:       tweetID,
		Misleading:    parseNoteList(dig(res, "misleading_birdwatch_notes", "notes")),
		NotMisleading: parseNoteList(dig(res, "not_misleading_birdwatch_notes", "notes")),
		CanWriteNote:  asBool(res["can_user_write_notes_on_post_author"]),
	}, nil
}

// parseNoteList maps one of the two note groups.
func parseNoteList(v any) []CommunityNoteEntry {
	var out []CommunityNoteEntry
	for _, it := range asSlice(v) {
		if n := parseNote(asMap(it)); n != nil {
			out = append(out, *n)
		}
	}
	return out
}

// parseNote maps a single note node. The note body and its classification live
// under data_v1, while the rating state sits on the note itself.
func parseNote(m map[string]any) *CommunityNoteEntry {
	if m == nil {
		return nil
	}
	id := asString(m["rest_id"])
	if id == "" {
		return nil
	}
	data := asMap(m["data_v1"])
	summary := asMap(data["summary"])
	return &CommunityNoteEntry{
		RestID:             id,
		Text:               asString(summary["text"]),
		Classification:     asString(data["classification"]),
		Tags:               noteTags(data),
		RatingStatus:       asString(m["rating_status"]),
		DecidedBy:          asString(m["decided_by"]),
		TrustworthySources: asBool(data["trustworthy_sources"]),
		IsMediaNote:        asBool(m["is_media_note"]),
		Language:           asString(m["language"]),
		CreatedAt:          asInt64(m["created_at"]),
		AuthorAlias:        asString(dig(m, "birdwatch_profile", "alias")),
		Sources:            noteSources(summary),
		TweetID:            asString(dig(m, "tweet_results", "result", "rest_id")),
	}
}

// noteTags reads whichever tag list the classification put the note in, because
// x.com names the field after the verdict rather than using one key.
func noteTags(data map[string]any) []string {
	var out []string
	for _, key := range []string{"misleading_tags", "not_misleading_tags"} {
		for _, t := range asSlice(data[key]) {
			if s := asString(t); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// noteSources pulls the links cited in the note text. x.com sends only the t.co
// form here, with no expanded url, so that is what the caller gets.
func noteSources(summary map[string]any) []TextLink {
	var out []TextLink
	for _, e := range asSlice(summary["entities"]) {
		url := asString(dig(asMap(e), "ref", "url"))
		if url == "" {
			continue
		}
		out = append(out, TextLink{URL: url, TCoURL: url})
	}
	return out
}
