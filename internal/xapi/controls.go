package xapi

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// EditControl is a tweet's edit history and edit window, as x.com reports it in
// edit_control. Every field is left out when x.com sent no usable value.
type EditControl struct {
	EditTweetIDs   []string `json:"edit_tweet_ids,omitempty"` // every version's id, oldest first
	EditableUntil  string   `json:"editable_until,omitempty"` // RFC 3339 UTC end of the edit window
	EditsRemaining *int     `json:"edits_remaining,omitempty"`
	IsEditEligible *bool    `json:"is_edit_eligible,omitempty"`
}

// replyPolicies maps x.com's conversation_control policy to the X API v2
// reply_settings value. The meaning of each policy comes from the web client's
// own reply-option labels: ByInvitation "Only accounts you mention can reply",
// Community "Accounts you follow can reply", Subscribers "Only Subscribers can
// reply", Verified "Only Verified accounts can reply".
var replyPolicies = map[string]string{
	"ByInvitation": "mentionedUsers",
	"Community":    "following",
	"Subscribers":  "subscribers",
	"Verified":     "verified",
}

// replyModes maps a reply_settings value to the conversation_control mode the
// web client sends for it: the inverse of replyPolicies, plus MyNetwork, which
// x.com reads back under its own name. "everyone" has no mode: the web client
// removes the control instead.
var replyModes = map[string]string{
	"following":      "Community",
	"mentionedUsers": "ByInvitation",
	"verified":       "Verified",
	"subscribers":    "Subscribers",
	"MyNetwork":      "MyNetwork",
}

// ReplyMode returns the conversation_control mode for a reply_settings value,
// "" for "everyone", and ErrBadInput for any other value, because x.com
// answers an unknown mode with HTTP 422.
func ReplyMode(setting string) (string, error) {
	if setting == "everyone" {
		return "", nil
	}
	if mode, ok := replyModes[setting]; ok {
		return mode, nil
	}
	return "", fmt.Errorf("%w: reply_settings must be everyone, following, mentionedUsers, verified, subscribers or MyNetwork, not %q", ErrBadInput, setting)
}

// SetReplySettings changes who can reply to one of the account's tweets:
// ConversationControlChange for a limit, ConversationControlDelete for
// "everyone". x.com answers another account's tweet with code 37 (403) and an
// id that names no tweet with code 214 "BadRequest: Tweet not found", which is
// returned as ErrNotFound.
func (c *XClient) SetReplySettings(tweetID, setting string) error {
	mode, err := ReplyMode(setting)
	if err != nil {
		return err
	}
	if mode == "" {
		err = c.writeDone("ConversationControlDelete", "tweet_conversation_control_delete", map[string]any{"tweet_id": tweetID})
	} else {
		err = c.writeDone("ConversationControlChange", "tweet_conversation_control_put", map[string]any{"tweet_id": tweetID, "mode": mode})
	}
	return tweetNotFound(err)
}

// tweetNotFound turns the reply-control answer for a tweet id that names
// nothing into ErrNotFound. Code 214 alone is not enough: x.com also uses it
// for other bad requests.
func tweetNotFound(err error) error {
	if up, ok := errors.AsType[*UpstreamError](err); ok && up.Code == 214 && up.Msg == "BadRequest: Tweet not found" {
		return fmt.Errorf("%s: %w: %s", up.Op, ErrNotFound, up.Msg)
	}
	return err
}

// parseEditControl reads an edit_control block. The newest version of an edited
// tweet carries its values under edit_control_initial; older versions and
// unedited tweets carry them flat. A value of the wrong type is left out, and a
// block with no usable value gives nil.
func parseEditControl(v any) *EditControl {
	ec := asMap(v)
	if initial := asMap(ec["edit_control_initial"]); initial != nil {
		ec = initial
	}
	out := EditControl{
		EditTweetIDs:   idList(ec["edit_tweet_ids"]),
		EditableUntil:  msEpochToISO(ec["editable_until_msecs"]),
		EditsRemaining: optCount(ec["edits_remaining"]),
		IsEditEligible: optBool(ec["is_edit_eligible"]),
	}
	if out.EditTweetIDs == nil && out.EditableUntil == "" && out.EditsRemaining == nil && out.IsEditEligible == nil {
		return nil
	}
	return &out
}

// replySettings maps a conversation_control block to its X API v2
// reply_settings value. x.com sends no block when anyone can reply, so a
// missing block is "everyone". A policy with no v2 value (MyNetwork, for
// example) keeps x.com's name; a block without a policy string gives "".
func replySettings(v any) string {
	if v == nil {
		return "everyone"
	}
	policy := asString(asMap(v)["policy"])
	if s, ok := replyPolicies[policy]; ok {
		return s
	}
	return policy
}

// idList returns v as a list of numeric ids, or nil when v is not a non-empty
// array of numeric strings.
func idList(v any) []string {
	items := asSlice(v)
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok || !isDigits(s) {
			return nil
		}
		ids = append(ids, s)
	}
	return ids
}

// msEpochToISO renders a positive millisecond epoch, sent as a numeric string
// or a number, as RFC 3339 UTC. Anything else gives "".
func msEpochToISO(v any) string {
	var ms int64
	switch n := v.(type) {
	case string:
		if !isDigits(n) {
			return ""
		}
		parsed, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return ""
		}
		ms = parsed
	case float64:
		ms = int64(n)
	}
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// optCount returns a non-negative whole count, sent as a numeric string or a
// number, or nil for anything else.
func optCount(v any) *int {
	switch n := v.(type) {
	case string:
		if !isDigits(n) {
			return nil
		}
		i, err := strconv.Atoi(n)
		if err != nil {
			return nil
		}
		return &i
	case float64:
		if n < 0 || n != float64(int(n)) {
			return nil
		}
		i := int(n)
		return &i
	}
	return nil
}
