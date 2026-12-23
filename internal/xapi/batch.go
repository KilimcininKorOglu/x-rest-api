package xapi

// Batch lookups and single-tweet engagement reads that do NOT use the shared
// timeline envelope. UsersByRestIds, UsersByScreenNames and
// TweetResultsByRestIds return a flat array under data.users / data.tweetResult,
// so they need their own tiny parsers.

// maxBatchIDs caps a single batch lookup, because x.com rejects oversized id lists.
const maxBatchIDs = 100

// parseUsersByIds reads data.users[].result into XUsers (UsersByRestIds and
// UsersByScreenNames). An entry without a user (an unknown id or handle) is skipped.
func parseUsersByIds(payload map[string]any) []XUser {
	var out []XUser
	for _, el := range asSlice(dig(payload, "data", "users")) {
		if u := parseUserResult(asMap(dig(asMap(el), "result"))); u != nil && u.RestID != "" {
			out = append(out, *u)
		}
	}
	return out
}

// parseTweetsByIds reads data.tweetResult[].result into Tweets
// (TweetResultsByRestIds). The response key is tweetResult even though it is a list.
func parseTweetsByIds(payload map[string]any) []Tweet {
	var out []Tweet
	for _, el := range asSlice(dig(payload, "data", "tweetResult")) {
		if tw := parseTweet(asMap(dig(asMap(el), "result"))); tw != nil {
			out = append(out, *tw)
		}
	}
	return out
}

// clampIDs trims a batch id list to maxBatchIDs.
func clampIDs(ids []string) []string {
	if len(ids) > maxBatchIDs {
		return ids[:maxBatchIDs]
	}
	return ids
}

// UsersByIDs fetches multiple profiles in one call (UsersByRestIds).
func (c *XClient) UsersByIDs(ids []string) ([]XUser, error) {
	payload, err := c.call("UsersByRestIds", map[string]any{"userIds": clampIDs(ids)})
	if err != nil {
		return nil, err
	}
	return parseUsersByIds(payload), nil
}

// identity reduces a profile to its id<->username mapping.
func identity(u XUser) UserIdentity {
	return UserIdentity{ID: u.RestID, Username: u.ScreenName}
}

// identities reduces profiles to their id<->username mappings.
func identities(users []XUser) []UserIdentity {
	out := make([]UserIdentity, 0, len(users))
	for _, u := range users {
		out = append(out, identity(u))
	}
	return out
}

// IdentitiesByIDs maps many numeric ids to {id, username} in one call, reusing
// UsersByIDs (UsersByRestIds).
func (c *XClient) IdentitiesByIDs(ids []string) ([]UserIdentity, error) {
	users, err := c.UsersByIDs(ids)
	if err != nil {
		return nil, err
	}
	return identities(users), nil
}

// ResolveHandles maps many @handles to {id, username} in one call, reusing
// ProfilesByHandles (UsersByScreenNames). Unknown handles are skipped.
func (c *XClient) ResolveHandles(handles []string) ([]UserIdentity, error) {
	users, err := c.ProfilesByHandles(handles)
	if err != nil {
		return nil, err
	}
	return identities(users), nil
}

// ProfilesByHandles fetches full profiles for many @handles in one call
// (UsersByScreenNames), in the order given. x.com answers an unknown or
// malformed handle with an empty entry, which is skipped, so one bad handle does
// not spoil the batch. A list with no usable handle makes no call.
func (c *XClient) ProfilesByHandles(handles []string) ([]XUser, error) {
	out := []XUser{}
	names := screenNames(handles)
	if len(names) == 0 {
		return out, nil
	}
	payload, err := c.call("UsersByScreenNames", map[string]any{"screen_names": names})
	if err != nil {
		return nil, err
	}
	return append(out, parseUsersByIds(payload)...), nil
}

// screenNames normalizes up to maxBatchIDs handles (an @ prefix or a profile URL
// becomes the bare handle) and drops the ones that end up empty.
func screenNames(handles []string) []string {
	out := make([]string, 0, len(handles))
	for _, h := range clampIDs(handles) {
		if n := normalizeHandle(h); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// LatestTweet returns a user's most recent tweet (handle or numeric id), or nil
// when the user has no tweets. It reads a single-item timeline page.
func (c *XClient) LatestTweet(handleOrID string) (*Tweet, error) {
	tweets, _, err := c.UserTweets(handleOrID, 1, "")
	if err != nil {
		return nil, err
	}
	if len(tweets) == 0 {
		return nil, nil
	}
	return &tweets[0], nil
}

// SplitUsers normalizes a mixed list of users (numeric ids, handles with or
// without an @, and profile URLs) and tells the ids from the handles, keeping
// the order. An entry that names no user, such as a URL of another site, is
// dropped.
func SplitUsers(users []string) (ids, handles []string) {
	for _, u := range users {
		switch n := normalizeHandle(u); {
		case isDigits(n):
			ids = append(ids, n)
		case n != "":
			handles = append(handles, n)
		}
	}
	return ids, handles
}

// TweetsByIDs fetches multiple tweets in one call (TweetResultsByRestIds).
func (c *XClient) TweetsByIDs(ids []string) ([]Tweet, error) {
	payload, err := c.call("TweetResultsByRestIds", map[string]any{"tweetIds": clampIDs(ids)})
	if err != nil {
		return nil, err
	}
	return parseTweetsByIds(payload), nil
}

// Favoriters returns the users who liked a tweet (mirrors Retweeters).
func (c *XClient) Favoriters(tweetID string, count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "Favoriters", map[string]any{"tweetId": tweetID},
		parseTimelineUsers, userKey, count, cursor)
}
