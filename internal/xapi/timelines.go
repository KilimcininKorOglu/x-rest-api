package xapi

import (
	"strconv"
	"strings"
	"time"
)

// Pure parsers for x.com GraphQL responses: dict -> records, no network, so they
// can be unit-tested against captured HAR bodies.
//
// The trick that keeps this small: nearly every list endpoint (UserTweets, search,
// replies, media, list, community, home, bookmarks, retweeters, followers) returns
// the same envelope: instructions -> entries -> itemContent -> tweet_results |
// user_results. x.com only varies the root it hangs under, so a recursive walk to
// the first "instructions" list is more robust than N hardcoded paths that rot on
// every frontend release.

// ---- safe traversal helpers over decoded JSON (map[string]any) -------------- //

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// asInt coerces the loosely-typed JSON value into an int. x.com returns counts as
// numbers but the view count as a numeric string, so both are handled.
func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		if i, err := strconv.Atoi(n); err == nil {
			return i
		}
	}
	return 0
}

// asInt64 coerces a JSON value to int64, for ms-epoch timestamps that overflow a
// 32-bit int.
func asInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case string:
		if i, err := strconv.ParseInt(n, 10, 64); err == nil {
			return i
		}
	}
	return 0
}

// asBool coerces a JSON value to bool (missing/other types yield false).
func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

// optBool returns v as a *bool, or nil when v is missing or not a JSON boolean,
// so an absent value stays distinct from false.
func optBool(v any) *bool {
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}

// clearViewerFlags drops the viewer flags from t and its nested tweets. A reply
// read without an account has no viewer, so its false values mean unknown.
func clearViewerFlags(t *Tweet) {
	if t == nil {
		return
	}
	t.ViewerLiked, t.ViewerRetweeted, t.ViewerBookmarked = nil, nil, nil
	clearViewerFlags(t.Quoted)
	clearViewerFlags(t.Retweeted)
}

// epochToISO renders an epoch value (ms as number or numeric string) as an
// RFC3339 UTC string; a non-numeric string is returned unchanged (already a
// date), and anything else yields "".
func epochToISO(v any) string {
	switch n := v.(type) {
	case float64:
		return time.UnixMilli(int64(n)).UTC().Format(time.RFC3339)
	case string:
		if ms, err := strconv.ParseInt(n, 10, 64); err == nil {
			return time.UnixMilli(ms).UTC().Format(time.RFC3339)
		}
		return n
	}
	return ""
}

// dig walks nested maps by key, returning the leaf value or nil.
func dig(m map[string]any, keys ...string) any {
	cur := any(m)
	for _, k := range keys {
		mm := asMap(cur)
		if mm == nil {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

// ---- envelope walk ---------------------------------------------------------- //

// findInstructions returns the first "instructions" list anywhere in obj,
// regardless of the op-specific root it hangs under.
func findInstructions(obj any) []any {
	switch v := obj.(type) {
	case map[string]any:
		if instr := asSlice(v["instructions"]); instr != nil {
			return instr
		}
		for _, val := range v {
			if r := findInstructions(val); r != nil {
				return r
			}
		}
	case []any:
		for _, val := range v {
			if r := findInstructions(val); r != nil {
				return r
			}
		}
	}
	return nil
}

// entries flattens AddEntries.entries and AddToModule.moduleItems into one list
// and applies each ReplaceEntry. x.com sends the bottom cursor of a later search
// page only as a ReplaceEntry, so without it paging stops at the second page.
// PinEntry also carries a single entry; it stays out on purpose.
func entries(payload map[string]any) []any {
	var out []any
	for _, ins := range instructions(payload) {
		m := asMap(ins)
		out = append(out, asSlice(m["entries"])...)
		out = append(out, asSlice(m["moduleItems"])...)
		if asString(m["type"]) == "TimelineReplaceEntry" {
			out = replaceEntry(out, m)
		}
	}
	return out
}

// instructions returns the timeline instructions of a GraphQL reply, searched
// under data when the reply has it.
func instructions(payload map[string]any) []any {
	root := any(payload)
	if d := asMap(payload["data"]); d != nil {
		root = d
	}
	return findInstructions(root)
}

// replaceEntry applies one TimelineReplaceEntry instruction: its entry takes the
// place of the entry whose entryId is entry_id_to_replace, or joins the list when
// no such entry came on this page. An instruction without an entry changes
// nothing.
func replaceEntry(es []any, ins map[string]any) []any {
	e := asMap(ins["entry"])
	if len(e) == 0 {
		return es
	}
	if id := asString(ins["entry_id_to_replace"]); id != "" {
		for i, old := range es {
			if asString(asMap(old)["entryId"]) == id {
				es[i] = e
				return es
			}
		}
	}
	return append(es, e)
}

// entryNode returns the content|item node of an entry.
func entryNode(entry any) map[string]any {
	e := asMap(entry)
	if node := asMap(e["content"]); node != nil {
		return node
	}
	return asMap(e["item"])
}

// itemContents yields every itemContent, unwrapping module entries
// (items[].item.itemContent).
func itemContents(es []any) []map[string]any {
	var out []map[string]any
	for _, it := range entryItems(es) {
		out = append(out, it.content)
	}
	return out
}

// entryItem is one itemContent with the entryId of the entry or module item it
// came under.
type entryItem struct {
	id      string
	content map[string]any
}

// entryItems yields every itemContent with its entryId, unwrapping module
// entries (items[].item.itemContent).
func entryItems(es []any) []entryItem {
	var out []entryItem
	for _, entry := range es {
		node := entryNode(entry)
		if it := asMap(node["itemContent"]); it != nil {
			out = append(out, entryItem{asString(asMap(entry)["entryId"]), it})
		}
		for _, sub := range asSlice(node["items"]) {
			sm := asMap(sub)
			si := asMap(dig(sm, "item", "itemContent"))
			if si == nil {
				si = asMap(sm["itemContent"])
			}
			if si != nil {
				out = append(out, entryItem{asString(sm["entryId"]), si})
			}
		}
	}
	return out
}

// cursor returns the paging cursor value of the given kind (default "Bottom").
func cursor(es []any, kind string) string {
	for _, entry := range es {
		node := entryNode(entry)
		if asString(node["entryType"]) == "TimelineTimelineCursor" &&
			asString(node["cursorType"]) == kind {
			return asString(node["value"])
		}
		if it := asMap(node["itemContent"]); it != nil && asString(it["cursorType"]) == kind {
			return asString(it["value"])
		}
	}
	return ""
}

// ---- tweet & user parsing --------------------------------------------------- //

// unwrapTweet resolves a tweet_results.result into a Tweet node, unwrapping
// TweetWithVisibilityResults and skipping TweetTombstone.
func unwrapTweet(result map[string]any) map[string]any {
	if result == nil {
		return nil
	}
	if asString(result["__typename"]) == "TweetWithVisibilityResults" {
		result = asMap(result["tweet"])
	}
	if asString(result["__typename"]) == "TweetTombstone" {
		return nil
	}
	return result
}

// textEntities decodes the three HTML entities x.com puts into the text of a
// short tweet. A full entity decoder would damage the text: it reads the &copy
// of "?a=1&copy=2" as a copyright sign.
var textEntities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">")

// tweetText returns the text as the author typed it: the long-form note text
// when present, which x.com sends raw, else legacy.full_text, which it encodes.
func tweetText(t, legacy map[string]any) string {
	note := asMap(dig(t, "note_tweet", "note_tweet_results", "result"))
	if txt := asString(note["text"]); txt != "" {
		return txt
	}
	return textEntities.Replace(asString(legacy["full_text"]))
}

// tweetAuthor returns the author's screen_name and display name from the tweet's
// embedded user_results.
func tweetAuthor(t map[string]any) (screenName, name string) {
	user := asMap(dig(t, "core", "user_results", "result"))
	uleg := asMap(user["legacy"])
	ucore := asMap(user["core"])
	screenName = asString(uleg["screen_name"])
	if screenName == "" {
		screenName = asString(ucore["screen_name"])
	}
	name = asString(uleg["name"])
	if name == "" {
		name = asString(ucore["name"])
	}
	return screenName, name
}

// parseTweet turns a tweet_results.result node into a Tweet, or nil when the node
// is not a usable Tweet.
func parseTweet(result map[string]any) *Tweet {
	return parseTweetDepth(result, 0)
}

// maxNestDepth bounds quote/retweet recursion so a quote-of-a-quote does not walk
// forever; one level of nesting is enough for callers.
const maxNestDepth = 1

// parseTweetDepth parses a tweet, following quoted/retweeted nesting only while
// depth is below maxNestDepth.
func parseTweetDepth(result map[string]any, depth int) *Tweet {
	t := unwrapTweet(result)
	if t == nil {
		return nil
	}
	legacy := asMap(t["legacy"])
	if legacy == nil {
		return nil
	}
	screenName, name := tweetAuthor(t)
	restID := asString(t["rest_id"])
	if restID == "" {
		restID = asString(legacy["id_str"])
	}
	_, isRetweet := legacy["retweeted_status_result"]
	quote, _ := legacy["is_quote_status"].(bool)
	tw := &Tweet{
		RestID:              restID,
		AuthorID:            asString(dig(t, "core", "user_results", "result", "rest_id")),
		UserScreenName:      screenName,
		UserName:            name,
		CreatedAt:           asString(legacy["created_at"]),
		Text:                tweetText(t, legacy),
		Lang:                asString(legacy["lang"]),
		ReplyCount:          asInt(legacy["reply_count"]),
		RetweetCount:        asInt(legacy["retweet_count"]),
		LikeCount:           asInt(legacy["favorite_count"]),
		QuoteCount:          asInt(legacy["quote_count"]),
		ViewCount:           asInt(dig(t, "views", "count")),
		BookmarkCount:       asInt(legacy["bookmark_count"]),
		IsRetweet:           isRetweet,
		IsQuote:             quote,
		IsAI:                parseAIGenerated(t, legacy),
		IsPaidPartnership:   asBool(dig(t, "content_disclosure", "advertising_disclosure", "is_paid_promotion")),
		ConversationID:      asString(legacy["conversation_id_str"]),
		InReplyToTweetID:    asString(legacy["in_reply_to_status_id_str"]),
		InReplyToUserID:     asString(legacy["in_reply_to_user_id_str"]),
		InReplyToScreenName: asString(legacy["in_reply_to_screen_name"]),
		Source:              sourceLabel(asString(t["source"])),
		Hashtags:            hashtags(legacy, "hashtags"),
		Cashtags:            hashtags(legacy, "symbols"),
		Mentions:            mentions(legacy),
		Links:               entityLinks(asMap(dig(legacy, "entities"))),
		Media:               parseMedia(legacy),
		Card:                parseCard(asMap(t["card"])),
		Article:             parseEmbeddedArticle(t),
		Place:               parsePlace(asMap(legacy["place"])),
		Coordinates:         parseCoordinates(legacy),
		CommunityNote:       parseCommunityNote(t),
		URL:                 tweetURL(screenName, restID),
		ViewerLiked:         optBool(legacy["favorited"]),
		ViewerRetweeted:     optBool(legacy["retweeted"]),
		ViewerBookmarked:    optBool(legacy["bookmarked"]),
		PossiblySensitive:   optBool(legacy["possibly_sensitive"]),
		EditControl:         parseEditControl(t["edit_control"]),
		ReplySettings:       replySettings(legacy["conversation_control"]),
		CommunityID:         communityID(t),
		GrokTranslation:     parseGrokTranslation(t["grok_translated_post_with_availability"]),
		CommunityNoteTranslation: parseGrokTranslation(dig(t, "birdwatch_pivot", "note",
			"grok_translated_community_note_with_availability")),
	}
	tw.Attribution, tw.AttributionLink = parseAttribution(legacy)
	if depth < maxNestDepth {
		tw.Quoted = parseTweetDepth(nestedResult(t, legacy, "quoted_status_result"), depth+1)
		tw.Retweeted = parseTweetDepth(nestedResult(t, legacy, "retweeted_status_result"), depth+1)
	}
	return tw
}

// communityID returns the id of the Community a tweet was posted in, read from
// community_results.result.id_str on the tweet node. A value that is not a
// number is dropped.
func communityID(t map[string]any) string {
	id := asString(dig(t, "community_results", "result", "id_str"))
	if !isDigits(id) {
		return ""
	}
	return id
}

// parseAIGenerated reports whether x.com labels the tweet's media as AI-generated.
// It reads the disclosure block first, then falls back to a grok_post_id, which
// x.com sets on media a user created with Grok. Both entity blocks are checked,
// because x.com repeats the same media under entities and extended_entities.
func parseAIGenerated(t, legacy map[string]any) bool {
	if asBool(dig(t, "content_disclosure", "ai_generated_disclosure", "has_ai_generated_media")) {
		return true
	}
	for _, block := range []string{"entities", "extended_entities"} {
		for _, it := range asSlice(dig(legacy, block, "media")) {
			if asString(asMap(it)["grok_post_id"]) != "" {
				return true
			}
		}
	}
	return false
}

// nestedResult finds a quoted/retweeted status result, checking both the tweet
// node and its legacy block, because the two schema generations place it
// differently.
func nestedResult(t, legacy map[string]any, key string) map[string]any {
	if r := asMap(dig(t, key, "result")); r != nil {
		return r
	}
	return asMap(dig(legacy, key, "result"))
}

// pickCount reads a count from the legacy block when that key is present, else
// from the newer node, because the two schema generations place counts
// differently and legacy is empty on the new one.
func pickCount(legacy map[string]any, legacyKey string, node map[string]any, nodeKey string) int {
	if v, ok := legacy[legacyKey]; ok {
		return asInt(v)
	}
	return asInt(node[nodeKey])
}

// firstNonEmpty returns a when it is set, else b. The two GraphQL schema
// generations carry the same field in different places, so a parser reads both
// and keeps whichever answered.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// parseUserResult turns a user_results.result node into an XUser.
func parseUserResult(result map[string]any) *XUser {
	if result == nil {
		return nil
	}
	legacy := asMap(result["legacy"])
	core := asMap(result["core"])
	// The newer schema drops legacy and moves the bio into profile_bio, the avatar
	// into avatar and the location into its own object, so every field is read from
	// whichever generation carries it.
	bio := asMap(result["profile_bio"])
	avatar := asMap(result["avatar"])

	location := firstNonEmpty(asString(dig(result, "location", "location")), asString(legacy["location"]))
	screenName := firstNonEmpty(asString(legacy["screen_name"]), asString(core["screen_name"]))
	name := firstNonEmpty(asString(legacy["name"]), asString(core["name"]))
	createdAt := firstNonEmpty(asString(legacy["created_at"]), asString(core["created_at"]))
	description := firstNonEmpty(asString(legacy["description"]), asString(bio["description"]))
	profileImage := firstNonEmpty(asString(legacy["profile_image_url_https"]), asString(avatar["image_url"]))
	banner := firstNonEmpty(asString(legacy["profile_banner_url"]), asString(dig(result, "banner", "image_url")))
	blueType := firstNonEmpty(asString(result["verified_type"]),
		firstNonEmpty(asString(legacy["verified_type"]), asString(dig(result, "verification", "verified_type"))))

	descEntities := asMap(dig(legacy, "entities", "description"))
	if len(descEntities) == 0 {
		descEntities = asMap(dig(bio, "entities", "description"))
	}
	verified := eitherTrue(legacy, "verified", asMap(result["verification"]), "verified")
	blue, _ := result["is_blue_verified"].(bool)
	protected := eitherTrue(legacy, "protected", asMap(result["privacy"]), "protected")
	// followers/following live in relationship_counts, tweet/media counts in
	// tweet_counts and likes in action_counts on the newer schema, where legacy
	// is empty.
	rc := asMap(result["relationship_counts"])
	tc := asMap(result["tweet_counts"])
	ac := asMap(result["action_counts"])
	// The viewer's relationship to the user; x.com sends it only on the newer
	// schema (no user node in any measured op carries it in legacy).
	rp := asMap(result["relationship_perspectives"])
	u := &XUser{
		RestID:           asString(result["rest_id"]),
		ScreenName:       screenName,
		Name:             name,
		Description:      description,
		FollowersCount:   pickCount(legacy, "followers_count", rc, "followers"),
		FriendsCount:     pickCount(legacy, "friends_count", rc, "following"),
		StatusesCount:    pickCount(legacy, "statuses_count", tc, "tweets"),
		FavouritesCount:  pickCount(legacy, "favourites_count", ac, "favorites_count"),
		ListedCount:      asInt(legacy["listed_count"]),
		MediaCount:       pickCount(legacy, "media_count", tc, "media_tweets"),
		Verified:         verified || blue,
		Blue:             blue,
		BlueType:         blueType,
		Protected:        protected,
		CreatedAt:        createdAt,
		Location:         location,
		URL:              userURL(screenName),
		ProfileImageURL:  profileImage,
		ProfileBannerURL: banner,
		PinnedTweetIDs:   pinnedTweetIDs(legacy, result),
		DescriptionLinks: entityLinks(descEntities),
		Website:          userWebsite(legacy, bio, result),
		ViewerFollowing:  optBool(rp["following"]),
		ViewerFollowedBy: optBool(rp["followed_by"]),
		ViewerBlocking:   optBool(rp["blocking"]),
		ViewerBlockedBy:  optBool(rp["blocked_by"]),
		ViewerMuting:     optBool(rp["muting"]),
		ViewerCanDM:      optBool(dig(result, "dm_permissions", "can_dm")),
	}
	u.ProfessionalType, u.ProfessionalCategory, u.ProfessionalCategoryID = userProfessional(result)
	u.ParodyCommentaryFanLabel = userLabel(result)
	return u
}

// userLabel reads parody_commentary_fan_label from the user node. "None" marks
// an account without a label and reads as empty; any other text is kept, so a
// label x.com adds later is not lost.
func userLabel(result map[string]any) string {
	label := asString(result["parody_commentary_fan_label"])
	if label == "None" {
		return ""
	}
	return label
}

// userProfessional reads the professional account type and its first category
// from the user node's professional object (x.com never puts it in legacy).
func userProfessional(result map[string]any) (kind, category string, categoryID int) {
	prof := asMap(result["professional"])
	var first map[string]any
	if cats := asSlice(prof["category"]); len(cats) > 0 {
		first = asMap(cats[0])
	}
	return asString(prof["professional_type"]), asString(first["name"]), asInt(first["id"])
}

// clearUserViewerFlags drops the viewer flags from u. A profile read without an
// account has no viewer, so the false values x.com sends mean unknown.
func clearUserViewerFlags(u *XUser) {
	u.ViewerFollowing, u.ViewerFollowedBy, u.ViewerBlocking = nil, nil, nil
	u.ViewerBlockedBy, u.ViewerMuting, u.ViewerCanDM = nil, nil, nil
}

// userWebsite reads the profile link. The expanded form sits in entities.url
// of legacy or, on the newer schema, of profile_bio; website.url only carries
// the t.co form, so it is the last resort.
func userWebsite(legacy, bio, result map[string]any) *TextLink {
	links := entityLinks(asMap(dig(legacy, "entities", "url")))
	if len(links) == 0 {
		links = entityLinks(asMap(dig(bio, "entities", "url")))
	}
	if len(links) > 0 {
		return &links[0]
	}
	if tco := asString(dig(result, "website", "url")); tco != "" {
		return &TextLink{URL: tco, TCoURL: tco}
	}
	return nil
}

// eitherTrue reports whether the flag is true in legacy or in the newer-schema
// node that replaced it (privacy.protected, verification.verified).
func eitherTrue(legacy map[string]any, legacyKey string, node map[string]any, nodeKey string) bool {
	a, _ := legacy[legacyKey].(bool)
	b, _ := node[nodeKey].(bool)
	return a || b
}

// pinnedTweetIDs reads the pinned ids from legacy or, on the newer schema,
// from pinned_items.
func pinnedTweetIDs(legacy, result map[string]any) []string {
	if ids := stringList(legacy["pinned_tweet_ids_str"]); len(ids) > 0 {
		return ids
	}
	return stringList(dig(result, "pinned_items", "tweet_ids_str"))
}

// parseUserByScreenName extracts the profile from a UserByScreenName response.
func parseUserByScreenName(payload map[string]any) *XUser {
	result := asMap(dig(payload, "data", "user", "result"))
	if result == nil {
		return nil
	}
	return parseUserResult(result)
}

// parseTimelineTweets returns the tweets and bottom cursor from any tweet timeline.
func parseTimelineTweets(payload map[string]any) ([]Tweet, string) {
	es := entries(payload)
	var tweets []Tweet
	for _, it := range itemContents(es) {
		if tw := parseTweet(asMap(dig(it, "tweet_results", "result"))); tw != nil {
			markPromoted(tw, it)
			tweets = append(tweets, *tw)
		}
	}
	return tweets, cursor(es, "Bottom")
}

// markPromoted flags a tweet x.com placed in a timeline as an ad. The mark sits
// on the timeline item, not on the tweet: itemContent carries promotedMetadata,
// and an empty object is no ad. The advertiser handle sits where promoted trends
// carry it.
func markPromoted(tw *Tweet, it map[string]any) {
	pm := asMap(it["promotedMetadata"])
	if len(pm) == 0 {
		return
	}
	tw.Promoted = true
	tw.AdvertiserScreenName = asString(dig(pm, "advertiser_results", "result", "core", "screen_name"))
}

// parseTimelineUsers returns the users and bottom cursor from any user timeline
// (retweeters, followers, ...).
func parseTimelineUsers(payload map[string]any) ([]XUser, string) {
	es := entries(payload)
	var users []XUser
	for _, it := range itemContents(es) {
		if u := parseUserResult(asMap(dig(it, "user_results", "result"))); u != nil && u.RestID != "" {
			users = append(users, *u)
		}
	}
	return users, cursor(es, "Bottom")
}
