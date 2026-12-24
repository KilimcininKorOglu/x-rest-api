package xapi

// XChat status read. XChat is x.com's separate end-to-end encrypted chat app
// (chat.x.com; the refresh scans it in embed.go). Its GetPublicKeysQuery tells
// whether a user has set XChat up and what the calling account may do in a
// chat with that user. The reply also carries the user's public keys,
// signatures and, on request, tokens: none of them leaves this file, and the
// tokens are never asked for.

import (
	"fmt"
	"strconv"
)

// XChatStatus is a user's XChat state. HasKeys and KeyCount count the XChat
// public keys the user has registered; a user with none has not set XChat up.
// The four flags are the user's chat permissions as x.com shows them to the
// account that made the read, so two accounts can get different values.
type XChatStatus struct {
	UserID             string `json:"user_id"`
	HasKeys            bool   `json:"has_keys"`
	KeyCount           int    `json:"key_count"`
	CanDM              bool   `json:"can_dm"`               // the account may send the user a direct message
	CanDMOnXChat       bool   `json:"can_dm_on_xchat"`      // the account may message the user on XChat
	DMBlocking         bool   `json:"dm_blocking"`          // x.com's dm_blocking flag
	PassesPremiumCheck bool   `json:"passes_premium_check"` // x.com's passes_premium_check flag
}

// XChatStatus reads the XChat state of a user given by @handle or numeric id.
// An id past int64 is ErrBadInput before any request: x.com answers a user id
// it cannot parse with HTTP 200 and a parse error (measured with "abc").
func (c *XClient) XChatStatus(handleOrID string) (*XChatStatus, error) {
	uid, err := c.resolveUID(handleOrID)
	if err != nil {
		return nil, err
	}
	if _, err := strconv.ParseInt(uid, 10, 64); err != nil {
		return nil, fmt.Errorf("%w: user id %q is out of range", ErrBadInput, uid)
	}
	payload, err := c.call("GetPublicKeysQuery", map[string]any{"ids": []string{uid}, "include_juicebox_tokens": false})
	if err != nil {
		return nil, err
	}
	return parseXChatStatus(payload, uid)
}

// parseXChatStatus reads the entry for uid from a GetPublicKeysQuery reply.
// A reply without the permissions, a permission flag or the key list is an
// error, so a changed reply never reads as a user with every flag off.
func parseXChatStatus(payload map[string]any, uid string) (*XChatStatus, error) {
	user, err := xchatUser(payload, uid)
	if err != nil {
		return nil, err
	}
	keys, ok := dig(user, "get_public_keys", "public_keys_with_token_map").([]any)
	if !ok {
		return nil, replyErrorf("GetPublicKeysQuery: reply for user %s has no key list", uid)
	}
	perms := asMap(user["chat_permissions"])
	s := &XChatStatus{UserID: uid, HasKeys: len(keys) > 0, KeyCount: len(keys)}
	flags := []struct {
		key string
		dst *bool
	}{
		{"can_dm", &s.CanDM},
		{"can_dm_on_xchat", &s.CanDMOnXChat},
		{"dm_blocking", &s.DMBlocking},
		{"passes_premium_check", &s.PassesPremiumCheck},
	}
	for _, f := range flags {
		v, ok := perms[f.key].(bool)
		if !ok {
			return nil, replyErrorf("GetPublicKeysQuery: chat permissions for user %s have no %s", uid, f.key)
		}
		*f.dst = v
	}
	return s, nil
}

// xchatUser returns the User result of the reply entry whose rest_id is uid.
// Measured: x.com answers an id it has no user for with an entry that has no
// result, which is ErrUserNotFound. What it answers for a suspended user is
// not measured, so a result of any other type is an error.
func xchatUser(payload map[string]any, uid string) (map[string]any, error) {
	for _, e := range asSlice(dig(payload, "data", "user_results_by_rest_ids")) {
		entry := asMap(e)
		if asString(entry["rest_id"]) != uid {
			continue
		}
		user := asMap(entry["result"])
		if user == nil {
			return nil, fmt.Errorf("%w: %q", ErrUserNotFound, uid)
		}
		if t := asString(user["__typename"]); t != "User" {
			return nil, replyErrorf("GetPublicKeysQuery: user %s is a %q, not a User", uid, t)
		}
		return user, nil
	}
	return nil, replyErrorf("GetPublicKeysQuery: reply has no entry for user %s", uid)
}
