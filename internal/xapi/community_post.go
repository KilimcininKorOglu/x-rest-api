package xapi

import "fmt"

// checkTweetCommunity refuses community fields the web client would not send:
// broadcast without a community, a community id that is not numeric, and a
// reply_settings value with a community, because the composer turns its
// reply controls off when a community is chosen.
func checkTweetCommunity(t TweetRequest) error {
	switch {
	case t.CommunityID == "" && t.Broadcast:
		return fmt.Errorf("%w: broadcast needs community_id", ErrBadInput)
	case t.CommunityID == "":
		return nil
	case !isDigits(t.CommunityID):
		return fmt.Errorf("%w: community_id must be a numeric id, got %q", ErrBadInput, t.CommunityID)
	case t.ReplySettings != "":
		return fmt.Errorf("%w: reply_settings cannot go with community_id", ErrBadInput)
	}
	return nil
}

// addCommunity puts t's community into the CreateTweet variables as the web
// client does: a semantic annotation of group 8, domain 31 and the community
// id, plus broadcast when the tweet is also shown to the account's followers.
func addCommunity(vars map[string]any, t TweetRequest) {
	if t.CommunityID == "" {
		return
	}
	vars["semantic_annotation_ids"] = []map[string]string{{"group_id": "8", "domain_id": "31", "entity_id": t.CommunityID}}
	if t.Broadcast {
		vars["broadcast"] = true
	}
}
