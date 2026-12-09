package xapi

import (
	"fmt"
	"strconv"
)

// MaxMediaTags is the web client's limit on users tagged in a tweet's media.
// x.com itself stored 11 tags and repeated ids, so the limit is kept here.
const MaxMediaTags = 10

// CheckMediaTags refuses a tag list the web client would not send: more than
// MaxMediaTags users, a user listed twice, or an id that is not a numeric
// user id. x.com answers a non-numeric id with an error and posts nothing.
func CheckMediaTags(ids []string) error {
	if len(ids) > MaxMediaTags {
		return fmt.Errorf("%w: %d tagged users; the limit is %d", ErrBadInput, len(ids), MaxMediaTags)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !isDigits(id) {
			return fmt.Errorf("%w: tagged user id must be numeric, got %q", ErrBadInput, id)
		}
		if _, err := strconv.ParseInt(id, 10, 64); err != nil {
			return fmt.Errorf("%w: tagged user id %s is out of range", ErrBadInput, id)
		}
		if seen[id] {
			return fmt.Errorf("%w: user %s is tagged twice", ErrBadInput, id)
		}
		seen[id] = true
	}
	return nil
}

// checkTweetTags refuses tags on a tweet without media, because x.com tags
// users in an attached item, and any list CheckMediaTags refuses.
func checkTweetTags(mediaIDs, taggedUsers []string) error {
	if len(taggedUsers) > 0 && len(mediaIDs) == 0 {
		return fmt.Errorf("%w: tagged users need attached media", ErrBadInput)
	}
	return CheckMediaTags(taggedUsers)
}

// mediaEntities builds the media_entities of a CreateTweet request. Like the
// web client it puts the same tagged_users list on every media item and sends
// no tagged_users key when nobody is tagged.
func mediaEntities(mediaIDs, taggedUsers []string) []map[string]any {
	ents := make([]map[string]any, 0, len(mediaIDs))
	for _, id := range mediaIDs {
		ent := map[string]any{"media_id": id}
		// x.com expects media_id as an int64, not a string.
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			ent["media_id"] = n
		}
		if len(taggedUsers) > 0 {
			ent["tagged_users"] = taggedUsers
		}
		ents = append(ents, ent)
	}
	return ents
}

// mediaTags reads the users tagged in one media item from
// features.all.tags. x.com keeps only users who allow tags, so this is the
// list x.com stored, not the list the author sent.
func mediaTags(mm map[string]any) []MediaTag {
	var out []MediaTag
	for _, t := range asSlice(dig(mm, "features", "all", "tags")) {
		tm := asMap(t)
		id := asString(tm["user_id"])
		if id == "" {
			continue
		}
		out = append(out, MediaTag{UserID: id, ScreenName: asString(tm["screen_name"]), Name: asString(tm["name"])})
	}
	return out
}
