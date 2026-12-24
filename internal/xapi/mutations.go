package xapi

import "cmp"

// Write mutations. These are gated behind ENABLE_WRITES at the server layer and
// perform real account actions, so they are kept separate from the read surfaces.

// CreateTweet posts a tweet. When replyToID is set it posts a reply; when quoteID
// is set it quotes that tweet; when mediaIDs are given (from UploadMedia) it
// attaches them. taggedUsers are user ids tagged in every attached item; x.com
// drops a user who does not allow tags without an error.
func (c *XClient) CreateTweet(text, replyToID string, mediaIDs, taggedUsers []string, quoteID string) (*Tweet, error) {
	return c.PostTweet(TweetRequest{Text: text, ReplyTo: replyToID, QuoteOf: quoteID, MediaIDs: mediaIDs, TaggedUsers: taggedUsers})
}

// TweetRequest is a tweet for PostTweet. ReplySettings takes a reply_settings
// value; "" and "everyone" let anyone reply. Poll attaches a text poll.
// CommunityID posts the tweet in that community; Broadcast also shows it to the
// account's followers.
type TweetRequest struct {
	Text, ReplyTo, QuoteOf string
	MediaIDs, TaggedUsers  []string
	ReplySettings          string
	Poll                   *PollRequest
	CommunityID            string
	Broadcast              bool
}

// CheckTweetRequest refuses a tweet before any account is used when the web
// client would not send it: bad media tags, an unknown reply_settings value, a
// poll outside the composer's limits or community fields it would not send.
func CheckTweetRequest(t TweetRequest) error {
	_, err := tweetVars(t)
	return err
}

// PostTweet posts a tweet as CreateTweet does, and also limits who can reply
// with the conversation_control the web client's composer sends. A poll is
// created as a card first and attached by its card_uri.
func (c *XClient) PostTweet(t TweetRequest) (*Tweet, error) {
	vars, err := tweetVars(t)
	if err != nil {
		return nil, err
	}
	if t.Poll != nil {
		uri, err := c.createPollCard(*t.Poll)
		if err != nil {
			return nil, err
		}
		vars["card_uri"] = uri
	}
	payload, err := c.call("CreateTweet", vars)
	if err != nil {
		return nil, err
	}
	res := asMap(dig(payload, "data", "create_tweet", "tweet_results", "result"))
	tw := parseTweet(res)
	if tw == nil {
		return nil, replyErrorf("CreateTweet: %s", responseErr(payload))
	}
	return tw, nil
}

// tweetVars builds the CreateTweet variables of t and refuses tags, a
// reply_settings value, a poll or community fields the web client would not
// send.
func tweetVars(t TweetRequest) (map[string]any, error) {
	if err := checkTweetTags(t.MediaIDs, t.TaggedUsers); err != nil {
		return nil, err
	}
	if err := checkTweetPoll(t); err != nil {
		return nil, err
	}
	if err := checkTweetCommunity(t); err != nil {
		return nil, err
	}
	mode, err := ReplyMode(cmp.Or(t.ReplySettings, "everyone"))
	if err != nil {
		return nil, err
	}
	vars := map[string]any{"tweet_text": t.Text}
	if t.ReplyTo != "" {
		vars["reply"] = map[string]any{
			"in_reply_to_tweet_id":   t.ReplyTo,
			"exclude_reply_user_ids": []string{},
		}
	}
	if t.QuoteOf != "" {
		vars["attachment_url"] = "https://x.com/i/status/" + t.QuoteOf
	}
	if len(t.MediaIDs) > 0 {
		vars["media"] = map[string]any{"media_entities": mediaEntities(t.MediaIDs, t.TaggedUsers), "possibly_sensitive": false}
	}
	if mode != "" {
		vars["conversation_control"] = map[string]any{"mode": mode}
	}
	addCommunity(vars, t)
	return vars, nil
}

// responseErr renders a GraphQL 200-with-errors payload's first error message, or
// a generic note when there is none, so a mutation that returns no result still
// surfaces why.
func responseErr(payload map[string]any) string {
	for _, e := range asSlice(payload["errors"]) {
		if m := asString(asMap(e)["message"]); m != "" {
			return m
		}
	}
	return "no result in response"
}

// FavoriteTweet likes a tweet by id.
func (c *XClient) FavoriteTweet(tweetID string) error {
	_, err := c.mutate("FavoriteTweet", map[string]any{"tweet_id": tweetID})
	return err
}

// CreateRetweet reposts a tweet by id and returns the new retweet's rest_id.
func (c *XClient) CreateRetweet(tweetID string) (string, error) {
	payload, err := c.mutate("CreateRetweet", map[string]any{"tweet_id": tweetID, "dark_request": false})
	if err != nil {
		return "", err
	}
	return asString(dig(payload, "data", "create_retweet", "retweet_results", "result", "rest_id")), nil
}

// DeleteTweet deletes a tweet by id.
func (c *XClient) DeleteTweet(tweetID string) error {
	_, err := c.mutate("DeleteTweet", map[string]any{"tweet_id": tweetID})
	return err
}

// UnfavoriteTweet removes a like from a tweet by id.
func (c *XClient) UnfavoriteTweet(tweetID string) error {
	_, err := c.mutate("UnfavoriteTweet", map[string]any{"tweet_id": tweetID})
	return err
}

// DeleteRetweet removes a repost. The variable is source_tweet_id (the original
// tweet's id), not the retweet's id.
func (c *XClient) DeleteRetweet(sourceTweetID string) error {
	_, err := c.mutate("DeleteRetweet", map[string]any{"source_tweet_id": sourceTweetID})
	return err
}

// HideReply hides a reply to one of the account's tweets. The account must be the
// conversation author; otherwise x.com returns a 200 with an authorization error
// (code 37), so check the tweet_moderate_put:"Done" result rather than the status.
func (c *XClient) HideReply(tweetID string) error {
	payload, err := c.call("ModerateTweet", map[string]any{"tweetId": tweetID})
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", "tweet_moderate_put")) != "Done" {
		return replyErrorf("ModerateTweet: %s", responseErr(payload))
	}
	return nil
}

// UnhideReply reverses HideReply, un-hiding a previously hidden reply by id. Like
// HideReply it must check tweet_unmoderate_put:"Done", because an authorization
// failure returns a 200 with an errors array.
func (c *XClient) UnhideReply(tweetID string) error {
	payload, err := c.call("UnmoderateTweet", map[string]any{"tweetId": tweetID})
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", "tweet_unmoderate_put")) != "Done" {
		return replyErrorf("UnmoderateTweet: %s", responseErr(payload))
	}
	return nil
}

// CreateBookmark bookmarks a tweet by id.
func (c *XClient) CreateBookmark(tweetID string) error {
	_, err := c.mutate("CreateBookmark", map[string]any{"tweet_id": tweetID})
	return err
}

// DeleteBookmark removes a bookmark by tweet id.
func (c *XClient) DeleteBookmark(tweetID string) error {
	_, err := c.mutate("DeleteBookmark", map[string]any{"tweet_id": tweetID})
	return err
}

// PinTweet pins one of the account's own tweets to its profile, replacing any
// tweet pinned before.
func (c *XClient) PinTweet(tweetID string) error {
	_, err := c.mutate("PinTweet", map[string]any{"tweet_id": tweetID})
	return err
}

// UnpinTweet removes the tweet from the account's profile pin.
func (c *XClient) UnpinTweet(tweetID string) error {
	_, err := c.mutate("UnpinTweet", map[string]any{"tweet_id": tweetID})
	return err
}

// JoinCommunity makes the account a member of an open community.
func (c *XClient) JoinCommunity(id string) error {
	return c.communityMembership("JoinCommunity", "community_join", id)
}

// LeaveCommunity removes the account from a community.
func (c *XClient) LeaveCommunity(id string) error {
	return c.communityMembership("LeaveCommunity", "community_leave", id)
}

// communityMembership runs a join or leave op. x.com answers with the
// community under data.<key>; a reply without it is a refusal (for example a
// community that needs moderator approval), never a silent success.
func (c *XClient) communityMembership(op, key, id string) error {
	payload, err := c.call(op, map[string]any{"communityId": id})
	if err != nil {
		return err
	}
	if asMap(dig(payload, "data", key)) == nil {
		return replyErrorf("%s: %s", op, responseErr(payload))
	}
	return nil
}

// writeDone runs a write op that answers data.<key>:"Done". The web client
// takes only "Done" as success, and so does this.
func (c *XClient) writeDone(op, key string, vars map[string]any) error {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", key)) != "Done" {
		return replyErrorf("%s: %s", op, responseErr(payload))
	}
	return nil
}

// queuedTweetRequest is the post_tweet_request the web client's draft and
// scheduled composers send for a text-only tweet. An edit replaces the stored
// request with it whole.
func queuedTweetRequest(text string) map[string]any {
	return map[string]any{
		"auto_populate_reply_metadata": false,
		"exclude_reply_user_ids":       []string{},
		"media_ids":                    []string{},
		"status":                       text,
		"thread_tweets":                []any{},
	}
}

// DraftTweets returns the account's saved drafts, newest first, as the raw
// GraphQL response (viewer.draft_list).
func (c *XClient) DraftTweets() (map[string]any, error) {
	return c.call("FetchDraftTweets", map[string]any{"ascending": false})
}

// CreateDraftTweet saves text as a draft and returns the draft's id. The
// request mirrors the web client's draft composer: a post_tweet_request with
// empty reply-exclusion, media and thread lists.
func (c *XClient) CreateDraftTweet(text string) (string, error) {
	payload, err := c.call("CreateDraftTweet", map[string]any{"post_tweet_request": queuedTweetRequest(text)})
	if err != nil {
		return "", err
	}
	id := asString(dig(payload, "data", "tweet", "rest_id"))
	if id == "" {
		return "", replyErrorf("CreateDraftTweet: %s", responseErr(payload))
	}
	return id, nil
}

// DeleteDraftTweet deletes a saved draft by id. x.com answers
// drafttweet_delete:"Done"; anything else is a failure.
func (c *XClient) DeleteDraftTweet(id string) error {
	payload, err := c.call("DeleteDraftTweet", map[string]any{"draft_tweet_id": id})
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", "drafttweet_delete")) != "Done" {
		return replyErrorf("DeleteDraftTweet: %s", responseErr(payload))
	}
	return nil
}

// EditDraftTweet replaces the text of a saved draft. x.com answers
// drafttweet_put:"Done", error 144 for a draft the account does not have, and
// error 170 for blank text.
func (c *XClient) EditDraftTweet(id, text string) error {
	return c.writeDone("EditDraftTweet", "drafttweet_put",
		map[string]any{"draft_tweet_id": id, "post_tweet_request": queuedTweetRequest(text)})
}

// ScheduledTweets returns the account's scheduled (unsent) tweets as the raw
// GraphQL response, because the shape is not the standard timeline envelope.
func (c *XClient) ScheduledTweets() (map[string]any, error) {
	return c.call("FetchScheduledTweets", nil)
}

// ScheduleTweet schedules a tweet for a future time (executeAt is unix seconds),
// returning the raw response.
func (c *XClient) ScheduleTweet(text string, executeAt int64) (map[string]any, error) {
	vars := map[string]any{
		"post_tweet_request": map[string]any{
			"auto_populate_reply_metadata": false,
			"status":                       text,
			"exclude_reply_user_ids":       []string{},
			"media_ids":                    []string{},
		},
		"execute_at": executeAt,
	}
	return c.call("CreateScheduledTweet", vars)
}

// EditScheduledTweet replaces the text and send time (unix seconds) of a
// scheduled tweet. x.com needs both: without execute_at it refuses with error
// 273, as for a time in the past. It answers scheduledtweet_put:"Done" and
// error 144 for a scheduled tweet the account does not have.
func (c *XClient) EditScheduledTweet(id, text string, executeAt int64) error {
	return c.writeDone("EditScheduledTweet", "scheduledtweet_put", map[string]any{
		"scheduled_tweet_id": id,
		"post_tweet_request": queuedTweetRequest(text),
		"execute_at":         executeAt,
	})
}

// DeleteScheduledTweet cancels a scheduled tweet by its scheduled-tweet id.
func (c *XClient) DeleteScheduledTweet(id string) error {
	_, err := c.mutate("DeleteScheduledTweet", map[string]any{"scheduled_tweet_id": id})
	return err
}

// RemoveFollower forces a user to stop following the authenticated account.
func (c *XClient) RemoveFollower(handleOrID string) error {
	uid, err := c.resolveUID(handleOrID)
	if err != nil {
		return err
	}
	_, err = c.call("RemoveFollower", map[string]any{"target_user_id": uid})
	return err
}

// CreateList creates a list and returns its id.
func (c *XClient) CreateList(name, description string, isPrivate bool) (string, error) {
	payload, err := c.call("CreateList", map[string]any{
		"isPrivate": isPrivate, "name": name, "description": description,
	})
	if err != nil {
		return "", err
	}
	// The created list arrives under data.create_list or data.list depending on
	// the schema generation; take id_str from whichever is present.
	id := asString(dig(payload, "data", "create_list", "id_str"))
	if id == "" {
		id = asString(dig(payload, "data", "list", "id_str"))
	}
	if id == "" {
		return "", replyErrorf("CreateList: %s", responseErr(payload))
	}
	return id, nil
}

// DeleteList deletes a list by id.
func (c *XClient) DeleteList(id string) error {
	_, err := c.mutate("DeleteList", map[string]any{"listId": id})
	return err
}

// UpdateList updates a list's name, description and/or visibility. Only non-nil
// fields are sent, so a caller can change one attribute without clobbering others.
func (c *XClient) UpdateList(id string, name, description *string, isPrivate *bool) error {
	vars := map[string]any{"listId": id}
	if name != nil {
		vars["name"] = *name
	}
	if description != nil {
		vars["description"] = *description
	}
	if isPrivate != nil {
		vars["isPrivate"] = *isPrivate
	}
	_, err := c.mutate("UpdateList", vars)
	return err
}

// ListAddMember adds a user to a list.
func (c *XClient) ListAddMember(listID, userID string) error {
	_, err := c.mutate("ListAddMember", map[string]any{"listId": listID, "userId": userID})
	return err
}

// ListRemoveMember removes a user from a list.
func (c *XClient) ListRemoveMember(listID, userID string) error {
	_, err := c.mutate("ListRemoveMember", map[string]any{"listId": listID, "userId": userID})
	return err
}

// MuteList mutes a list by id.
func (c *XClient) MuteList(id string) error {
	_, err := c.mutate("MuteList", map[string]any{"listId": id})
	return err
}

// UnmuteList unmutes a list by id.
func (c *XClient) UnmuteList(id string) error {
	_, err := c.mutate("UnmuteList", map[string]any{"listId": id})
	return err
}

// CreateNoteTweet posts a long-form tweet (X Premium). When replyToID is set, it
// posts a reply.
func (c *XClient) CreateNoteTweet(text, replyToID string) (*Tweet, error) {
	vars := map[string]any{"tweet_text": text}
	if replyToID != "" {
		vars["reply"] = map[string]any{
			"in_reply_to_tweet_id":   replyToID,
			"exclude_reply_user_ids": []string{},
		}
	}
	payload, err := c.call("CreateNoteTweet", vars)
	if err != nil {
		return nil, err
	}
	res := asMap(dig(payload, "data", "notetweet_create", "tweet_results", "result"))
	tw := parseTweet(res)
	if tw == nil {
		return nil, replyErrorf("CreateNoteTweet: %s", responseErr(payload))
	}
	return tw, nil
}
