package xapi

import (
	"errors"
	"fmt"
	"net/url"
)

const dmPermissionsURL = "https://x.com/i/api/1.1/dm/permissions.json"

// dmNoAccount is the dm/permissions error_code for a user id with no account
// (measured: id 1 gives 108; accounts that refuse DMs give 349).
const dmNoAccount = 108

// ErrDMRefused means the user does not take direct messages from this account
// (dm/permissions reports can_dm false). The server answers 403 and leaves the
// account enabled and unlocked, because the cookie works.
var ErrDMRefused = errors.New("the user does not take direct messages from this account")

// SendDirectMessageToUser sends text to the user with the numeric id userID,
// as the web client's compose screen does: it first asks dm/permissions
// whether the account may message the user, then posts to dm/new2.json with
// recipient_ids, and x.com opens the conversation when there is none. A
// refusal sends nothing: ErrUserNotFound for an id with no account, else
// ErrDMRefused carrying x.com's code.
func (c *XClient) SendDirectMessageToUser(userID, text string) (*DirectMessage, error) {
	if !isDigits(userID) {
		return nil, fmt.Errorf("%w: user id must be a numeric id, got %q", ErrBadInput, userID)
	}
	if err := c.checkCanDM(userID); err != nil {
		return nil, err
	}
	return c.postDM(map[string]any{"recipient_ids": userID}, DirectMessage{RecipientID: userID, Text: text})
}

// checkCanDM asks dm/permissions whether the account may message userID.
func (c *XClient) checkCanDM(userID string) error {
	out, err := c.callFormGet("DMPermissions", dmPermissionsURL, url.Values{"recipient_ids": {userID}, "dm_users": {"true"}})
	if err != nil {
		return err
	}
	perm := asMap(dig(out, "permissions", "id_keys", userID))
	can, ok := perm["can_dm"].(bool)
	switch {
	case !ok:
		return replyErrorf("DMPermissions: no can_dm answer for user %s", userID)
	case can:
		return nil
	case asInt(perm["error_code"]) == dmNoAccount:
		return fmt.Errorf("%w: no account has id %s", ErrUserNotFound, userID)
	}
	return fmt.Errorf("%w (x.com code %d)", ErrDMRefused, asInt(perm["error_code"]))
}
