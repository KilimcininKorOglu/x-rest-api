package xapi

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// ErrNotFound means x.com has no object with the requested id (it answered a
// write with error 34 or 144 and no data); the server answers 404 and leaves
// the account alone.
var ErrNotFound = errors.New("not found")

// ErrConflict means the request is well formed but the object's state refuses
// it (x.com files such a GraphQL error under FailedPrecondition, measured on the
// X Calls ops: "event is cancelled", "no calendar linked"); the server answers
// 409 and leaves the account alone.
var ErrConflict = errors.New("conflict")

// HasData reports whether v holds any value other than empty objects, empty
// lists, nulls and __typename tags. It looks through nested objects, so
// {"list":{"__typename":"List"}} and {"list":{"tweets_timeline":{}}} hold no
// data.
func HasData(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case map[string]any:
		for k, val := range t {
			if k != "__typename" && HasData(val) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(t, HasData)
	}
	return true
}

// mutate runs a write op. x.com answers a write it did not carry out with HTTP
// 200, an errors list and no data (an id that names no tweet or list, or one it
// cannot parse); call returns that as an error (dataLessReplyError), so the
// caller never reports a change that did not happen. A reply that carries data
// is a result even with errors: list updates come back with error 214 and the
// updated list.
func (c *XClient) mutate(op string, vars map[string]any) (map[string]any, error) {
	return c.call(op, vars)
}

// dataLessReplyError returns the failure in a GraphQL reply that holds errors
// and no data, or nil. It applies to reads and writes alike: a parsed read
// would otherwise take such a reply for an empty result and answer 200. Codes
// 34 and 144 mean the id names nothing, and 441 that a community does not
// exist (measured on CreateTweet), so they give ErrNotFound, as does an error
// named NotFound; an error named FailedPrecondition gives ErrConflict. Any
// other code is an UpstreamError that keeps x.com's code, so the server acts
// on it as on any other upstream error (326 disables the account). An error
// x.com files under the Permissions kind (code 37 for a feature the account
// lacks) carries status 403, so the caller gets 403 instead of 502.
func dataLessReplyError(op string, payload map[string]any) error {
	errs := asSlice(payload["errors"])
	if len(errs) == 0 || HasData(payload["data"]) {
		return nil
	}
	first := asMap(errs[0])
	msg := asString(first["message"])
	code, isNum := first["code"].(float64)
	if (isNum && (code == 34 || code == 144 || code == 441)) || errorNamed(first, "NotFound") {
		return fmt.Errorf("%s: %w: %s", op, ErrNotFound, msg)
	}
	if errorNamed(first, "FailedPrecondition") {
		return fmt.Errorf("%s: %w: %s", op, ErrConflict, msg)
	}
	status := http.StatusOK
	if asString(dig(first, "extensions", "kind")) == "Permissions" {
		status = http.StatusForbidden
	}
	return &UpstreamError{Op: op, Status: status, Body: msg, Code: int(code), Msg: msg}
}

// errorNamed reports whether a GraphQL error is filed under name, at the top
// or in its extensions. The X Calls ops answer with such named errors and no
// code (measured: "NotFound: unknown event_id" for an unknown event id,
// "FailedPrecondition: event is cancelled" for a write to a cancelled event).
func errorNamed(e map[string]any, name string) bool {
	return asString(e["name"]) == name || asString(dig(e, "extensions", "name")) == name
}
