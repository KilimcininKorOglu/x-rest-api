package xapi

import (
	"fmt"
	"net/url"
	"regexp"
)

// Follow requests. A protected account receives requests to follow it, and an
// account asks to follow a protected user. These are REST 1.1 calls the web
// client makes: friendships/incoming and friendships/outgoing list the pending
// user ids, friendships/accept, deny and cancel act on one (user_id). With no
// request pending for the user, x.com answers 409 code 49, which passes on.

// FollowRequestsIncoming and FollowRequestsOutgoing name the two pending lists.
const (
	FollowRequestsIncoming = "incoming"
	FollowRequestsOutgoing = "outgoing"
)

// followRequestCursor is the form of an x.com friendships cursor: a signed
// integer, -1 for the first page.
var followRequestCursor = regexp.MustCompile(`^-?[0-9]{1,19}$`)

// AcceptFollowRequest lets a user given by @handle or numeric id follow the
// account (friendships/accept).
func (c *XClient) AcceptFollowRequest(handleOrID string) error {
	return c.userAction("AcceptFollowRequest", "friendships/accept", handleOrID)
}

// DenyFollowRequest refuses a user's request to follow the account
// (friendships/deny).
func (c *XClient) DenyFollowRequest(handleOrID string) error {
	return c.userAction("DenyFollowRequest", "friendships/deny", handleOrID)
}

// CancelFollowRequest withdraws the account's own pending request to follow a
// protected user (friendships/cancel).
func (c *XClient) CancelFollowRequest(handleOrID string) error {
	return c.userAction("CancelFollowRequest", "friendships/cancel", handleOrID)
}

// FollowRequests reads one page of the pending follow requests, direction
// FollowRequestsIncoming (users asking to follow the account) or
// FollowRequestsOutgoing (users the account asked to follow), and returns the
// users with the cursor of the next page ("" at the end). A page holds up to
// maxBatchIDs ids, so one UsersByRestIds call turns all of them into users.
func (c *XClient) FollowRequests(direction, cursor string) ([]XUser, string, error) {
	if direction != FollowRequestsIncoming && direction != FollowRequestsOutgoing {
		return nil, "", fmt.Errorf("%w: follow request list %q", ErrBadInput, direction)
	}
	if cursor == "" {
		cursor = "-1"
	}
	if !followRequestCursor.MatchString(cursor) {
		return nil, "", fmt.Errorf("%w: cursor must be an integer, got %q", ErrBadInput, cursor)
	}
	params := url.Values{"stringify_ids": {"true"}, "count": {fmt.Sprint(maxBatchIDs)}, "cursor": {cursor}}
	out, err := c.callFormGet("FollowRequests", "https://x.com/i/api/1.1/friendships/"+direction+".json", params)
	if err != nil {
		return nil, "", err
	}
	next := asString(out["next_cursor_str"])
	if next == "0" {
		next = ""
	}
	ids := stringIDs(out["ids"])
	if len(ids) == 0 {
		return nil, next, nil
	}
	users, err := c.UsersByIDs(ids)
	if err != nil {
		return nil, "", err
	}
	return users, next, nil
}

// stringIDs reads a list of string ids (stringify_ids=true), skipping any
// entry that is not a string.
func stringIDs(v any) []string {
	var ids []string
	for _, el := range asSlice(v) {
		if s, ok := el.(string); ok && s != "" {
			ids = append(ids, s)
		}
	}
	return ids
}
