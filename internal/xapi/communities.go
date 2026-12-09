package xapi

import "fmt"

// Community is an x.com Community as CommunityByRestId returns it. Role is the
// reading account's role in it (NonMember or Member, as measured).
type Community struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description,omitempty"`
	CreatedAt      string          `json:"created_at,omitempty"`
	MemberCount    int             `json:"member_count"`
	ModeratorCount int             `json:"moderator_count"`
	JoinPolicy     string          `json:"join_policy,omitempty"`
	InvitesPolicy  string          `json:"invites_policy,omitempty"`
	NSFW           bool            `json:"is_nsfw"`
	TopicID        string          `json:"topic_id,omitempty"`
	TopicName      string          `json:"topic_name,omitempty"`
	SearchTags     []string        `json:"search_tags"`
	Question       string          `json:"question,omitempty"`
	Role           string          `json:"role,omitempty"`
	BannerURL      string          `json:"banner_url,omitempty"`
	Rules          []CommunityRule `json:"rules"`
	Creator        *XUser          `json:"creator,omitempty"`
	Admin          *XUser          `json:"admin,omitempty"`
	MembersPreview []XUser         `json:"members_preview"`
}

// CommunityRule is one rule a Community's moderators set.
type CommunityRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// CommunityInfo returns a Community's details. x.com answers an id it has no
// Community for with a CommunityUnavailable result, so CommunityInfo returns
// nil and no error for one.
func (c *XClient) CommunityInfo(id string) (*Community, error) {
	payload, err := c.call("CommunityByRestId", map[string]any{"communityId": id})
	if err != nil {
		return nil, err
	}
	res := asMap(dig(payload, "data", "communityResults", "result"))
	if res == nil {
		return nil, fmt.Errorf("CommunityInfo: %s", responseErr(payload))
	}
	return parseCommunity(res), nil
}

// parseCommunity maps a communityResults.result node. Any type but Community,
// or a Community without a numeric id, gives nil.
func parseCommunity(m map[string]any) *Community {
	id := asString(m["id_str"])
	if asString(m["__typename"]) != "Community" || !isDigits(id) {
		return nil
	}
	return &Community{
		ID:             id,
		Name:           asString(m["name"]),
		Description:    asString(m["description"]),
		CreatedAt:      epochToISO(m["created_at"]),
		MemberCount:    asInt(m["member_count"]),
		ModeratorCount: asInt(m["moderator_count"]),
		JoinPolicy:     asString(m["join_policy"]),
		InvitesPolicy:  asString(m["invites_policy"]),
		NSFW:           asBool(m["is_nsfw"]),
		TopicID:        asString(dig(m, "primary_community_topic", "topic_id")),
		TopicName:      asString(dig(m, "primary_community_topic", "topic_name")),
		SearchTags:     communityTags(m["search_tags"]),
		Question:       asString(m["question"]),
		Role:           asString(m["role"]),
		BannerURL:      communityBanner(m),
		Rules:          communityRules(m["rules"]),
		Creator:        communityUser(dig(m, "creator_results", "result")),
		Admin:          communityUser(dig(m, "admin_results", "result")),
		MembersPreview: communityFacepile(m["members_facepile_results"]),
	}
}

// communityTags keeps the non-empty strings of search_tags.
func communityTags(v any) []string {
	tags := []string{}
	for _, t := range asSlice(v) {
		if s := asString(t); s != "" {
			tags = append(tags, s)
		}
	}
	return tags
}

// communityBanner is the moderators' own banner, else the default x.com set.
func communityBanner(m map[string]any) string {
	return firstNonEmpty(
		asString(dig(m, "custom_banner_media", "media_info", "original_img_url")),
		asString(dig(m, "default_banner_media", "media_info", "original_img_url")))
}

// communityRules maps the rules list; a rule without an id is dropped.
func communityRules(v any) []CommunityRule {
	rules := []CommunityRule{}
	for _, r := range asSlice(v) {
		rm := asMap(r)
		id := asString(rm["rest_id"])
		if id == "" {
			continue
		}
		rules = append(rules, CommunityRule{ID: id, Name: asString(rm["name"]), Description: asString(rm["description"])})
	}
	return rules
}

// communityUser maps a user result node; a node without a rest_id is no user.
func communityUser(v any) *XUser {
	m := asMap(v)
	if asString(m["rest_id"]) == "" {
		return nil
	}
	return parseUserResult(m)
}

// communityFacepile maps the members x.com shows on the Community page.
func communityFacepile(v any) []XUser {
	users := []XUser{}
	for _, f := range asSlice(v) {
		if u := communityUser(dig(asMap(f), "result")); u != nil {
			users = append(users, *u)
		}
	}
	return users
}
