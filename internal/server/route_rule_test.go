package server

import (
	"regexp"
	"strings"
	"testing"
)

// staticSegments is the closed set of fixed /v1 path segments (route rule 7).
// The only action words are rsvp, refresh, search, lookup, vote and
// cancellations; every other segment names a thing, and a toggle is the thing
// it sets (POST turns it on, DELETE off). A new segment is added here on
// purpose, after checking that an existing one does not already say it.
var staticSegments = setOf(
	"about", "affiliates", "ai", "alt-text", "analytics", "article-tweets", "articles",
	"banner", "block", "blocks", "bookmark", "bookmarks", "broadcasts",
	"calendars", "calls", "cancellations", "categories", "chat", "closest",
	"communities", "community-notes", "contributors", "conversations", "creators",
	"dm", "drafts", "explore", "external", "feeds", "folders", "follow",
	"follow-requests", "follower", "followers", "followers-you-know", "following",
	"grok", "grok-translation", "hashflags", "hashtags", "hidden", "hide",
	"highlights", "history", "home", "id", "identities", "image", "inbox",
	"incoming", "jobs", "latest", "latest-tweets", "like", "likers", "likes",
	"list-memberships", "lists", "live", "locations", "long", "lookup", "me",
	"media", "members", "membership", "mentions", "messages", "metadata",
	"moderators", "mute", "mutes", "note-translation", "notes", "notifications",
	"oembed", "outgoing", "overview", "password", "people", "pin", "popular",
	"posts", "posts-only", "profile", "public-data", "quotes", "rating", "refresh",
	"reminder", "replies", "replies-only", "reply-settings", "reposts", "retweet",
	"retweeters", "rsvp", "scheduled-tweets", "search", "sidebar", "single",
	"spaces", "stories", "stream", "subscribers", "subscription", "subscriptions",
	"suggestions", "syndication", "thread", "timeline", "topics", "translation",
	"trends", "tweets", "username", "users", "verified-followers", "vote",
	"without-hashtags", "xchat",
)

// pathParams is the closed set of {param} names: one name per kind of value.
var pathParams = setOf(
	"{tweetId}", "{handle}", "{userId}", "{listId}", "{communityId}", "{noteId}",
	"{folderId}", "{draftId}", "{scheduledTweetId}", "{callId}", "{mediaId}",
	"{spaceId}", "{broadcastId}", "{jobId}", "{topicId}", "{trendId}",
	"{conversationId}", "{woeid}", "{feedId}", "{alias}", "{provider}", "{tag}",
	"{slug}", "{sort}", "{category}", "{topic}", "{lat}", "{long}", "{lang}",
)

// paramExceptions are the two places where a segment takes another {param}
// than it takes everywhere else: lists under a user are named by slug, and a
// DM to a user needs the numeric id.
var paramExceptions = setOf("/v1/users/{handle}/lists/{slug}", "/v1/dm/users/{userId}")

var kebabSegment = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}

// TestRouteRule checks every /v1 route against the written route rule: no
// query parameter, every fixed segment from the closed kebab-case list, every
// {param} from the closed name list, and each parent segment followed by one
// {param} name only, save the two named exceptions. A list entry no route uses
// fails too, so the lists stay the exact surface.
func TestRouteRule(t *testing.T) {
	c := &routeRule{t: t, used: map[string]bool{}, bound: map[string]string{}}
	for _, rt := range (&Server{}).v1Routes() {
		for _, p := range rt.Params {
			if p.In == "query" {
				t.Errorf("%s %s: parameter %s is in the query string", rt.Method, rt.Path, p.Name)
			}
		}
		c.path(rt.Path)
	}
	for _, list := range []map[string]bool{staticSegments, pathParams, paramExceptions} {
		for name := range list {
			if !c.used[name] {
				t.Errorf("the route rule lists %q, which no route uses", name)
			}
		}
	}
}

// routeRule collects what the routes use and which {param} follows each
// parent segment.
type routeRule struct {
	t     *testing.T
	used  map[string]bool
	bound map[string]string
}

func (c *routeRule) path(p string) {
	segs := strings.Split(strings.TrimPrefix(p, "/v1/"), "/")
	for i, seg := range segs {
		c.used[seg] = true
		if strings.HasPrefix(seg, "{") {
			c.param(p, segs, i)
			continue
		}
		if !staticSegments[seg] || !kebabSegment.MatchString(seg) {
			c.t.Errorf("%s: segment %q is not in the closed kebab-case segment list", p, seg)
		}
	}
}

func (c *routeRule) param(p string, segs []string, i int) {
	seg := segs[i]
	if !pathParams[seg] {
		c.t.Errorf("%s: parameter %s is not in the closed name list", p, seg)
	}
	if i == 0 {
		c.t.Errorf("%s starts with a parameter", p)
		return
	}
	prefix := "/v1/" + strings.Join(segs[:i+1], "/")
	if paramExceptions[prefix] {
		c.used[prefix] = true
		return
	}
	parent := segs[i-1]
	if was, ok := c.bound[parent]; ok && was != seg {
		c.t.Errorf("%s: %s is followed by %s here and by %s elsewhere", p, parent, seg, was)
	}
	c.bound[parent] = seg
}
