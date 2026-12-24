package xapi

import "fmt"

// listPaginate pages a list timeline op (tweets, members, subscribers). x.com
// answers an id that names no list the account can see with an empty object
// under data.list.<field>, while an empty list it can see carries a timeline
// there, so that reply is ErrNotFound and not an empty result.
func listPaginate[T any](
	c *XClient, op, field, listID string,
	parse func(map[string]any) ([]T, string), key func(T) string, count int, cursor string,
) ([]T, string, error) {
	page := pageFetch(c, op, map[string]any{"listId": listID})
	fetch := func(cur string) (map[string]any, error) {
		payload, err := page(cur)
		if err == nil && listGone(payload, field) {
			return nil, fmt.Errorf("%s: %w: list %s", op, ErrNotFound, listID)
		}
		return payload, err
	}
	return pageThrough(fetch, parse, key, count, cursor, endRule(op))
}

// listGone reports a list timeline reply whose data.list.<field> is an empty
// object and that carries no errors, the reply for a list the account cannot
// see. x.com empties the same field when it fails to read a real list (a
// cursor it cannot use gives a DependencyError), so a reply with errors never
// names the list as missing.
func listGone(payload map[string]any, field string) bool {
	tl, ok := dig(payload, "data", "list", field).(map[string]any)
	return ok && len(tl) == 0 && len(asSlice(payload["errors"])) == 0
}

// List parsing. A List can arrive as a standalone `data.list` (ListByRestId,
// UpdateList) or as timeline entries whose itemContent carries a `list` object
// (ListsManagementPageTimeline). Both feed parseList.

// ListInfo returns a single list's metadata (ListByRestId). x.com answers an
// unknown list id with a list that only echoes the id and has no name, which
// every real list has, so ListInfo returns nil and no error for one.
func (c *XClient) ListInfo(id string) (*List, error) {
	payload, err := c.call("ListByRestId", map[string]any{"listId": id})
	if err != nil {
		return nil, err
	}
	l := parseList(asMap(dig(payload, "data", "list")))
	if l == nil {
		return nil, replyErrorf("ListInfo: %s", responseErr(payload))
	}
	if l.Name == "" {
		return nil, nil
	}
	return l, nil
}

// ListBySlug resolves a list by its owner's handle and slug (ListBySlug).
func (c *XClient) ListBySlug(owner, slug string) (*List, error) {
	payload, err := c.call("ListBySlug", map[string]any{"screenName": owner, "listSlug": slug})
	if err != nil {
		return nil, err
	}
	// The list arrives under one of a few schema paths; try each.
	raw := asMap(dig(payload, "data", "list_by_slug"))
	if raw == nil {
		raw = asMap(dig(payload, "data", "user_by_screen_name", "list"))
	}
	if raw == nil {
		raw = asMap(dig(payload, "data", "list"))
	}
	l := parseList(raw)
	if l == nil {
		return nil, replyErrorf("ListBySlug: %s", responseErr(payload))
	}
	return l, nil
}

// SubscribeList subscribes the account to a list.
func (c *XClient) SubscribeList(id string) error {
	return c.listSubscription("ListSubscribe", "list_subscribe_v3", id)
}

// UnsubscribeList removes the account's subscription to a list.
func (c *XClient) UnsubscribeList(id string) error {
	return c.listSubscription("ListUnsubscribe", "list", id)
}

// listSubscription runs a subscribe or unsubscribe op. x.com answers both with
// the list under data.<key>; a reply without it (an errors-only 200) is a
// failure, so the caller never reports a change that did not happen.
func (c *XClient) listSubscription(op, key, id string) error {
	payload, err := c.call(op, map[string]any{"listId": id})
	if err != nil {
		return err
	}
	if parseList(asMap(dig(payload, "data", key))) == nil {
		return replyErrorf("%s: %s", op, responseErr(payload))
	}
	return nil
}

// parseList builds a List from a raw list object, or nil when it has no id.
func parseList(raw map[string]any) *List {
	if raw == nil {
		return nil
	}
	id := asString(raw["id_str"])
	if id == "" {
		return nil
	}
	return &List{
		ID:              id,
		Name:            asString(raw["name"]),
		Description:     asString(raw["description"]),
		CreatedAt:       epochToISO(raw["created_at"]),
		CreatedBy:       asString(dig(raw, "user_results", "result", "rest_id")),
		MemberCount:     asInt(raw["member_count"]),
		SubscriberCount: asInt(raw["subscriber_count"]),
		IsFollowing:     asBool(raw["following"]),
		IsMember:        asBool(raw["is_member"]),
		Private:         asString(raw["mode"]) == "Private",
	}
}

// parseListsTimeline returns the lists and bottom cursor from a
// ListsManagementPageTimeline response; the itemContent carries a `list` object.
func parseListsTimeline(payload map[string]any) ([]List, string) {
	es := entries(payload)
	var lists []List
	for _, it := range itemContents(es) {
		if l := parseList(asMap(it["list"])); l != nil {
			lists = append(lists, *l)
		}
	}
	return lists, cursor(es, "Bottom")
}

// listKey dedups lists by id across paginated pages.
func listKey(l List) string { return l.ID }
