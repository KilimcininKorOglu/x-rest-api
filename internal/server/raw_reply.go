package server

import (
	"net/http"
	"slices"

	"x-rest-api/internal/xapi"
)

// callRaw runs a raw GraphQL read and turns a reply that carries errors and no
// data into an error. x.com sends such failures with HTTP 200 (a denied bookmark
// folders read, an unknown timeline id); passing them through would answer the
// caller with a success.
func callRaw(c *xapi.XClient, op string, vars map[string]any, cursor string, count int) (map[string]any, error) {
	m, err := c.CallRaw(op, vars, cursor, count)
	if err != nil {
		return nil, err
	}
	if err := rawReplyError(op, m); err != nil {
		return nil, err
	}
	return m, nil
}

// rawReplyError returns the failure in a raw reply whose data holds nothing, or
// nil when the reply is a result (full, partial or empty). An error x.com files
// under the Permissions kind is 403; any other is a 2xx upstream error, which
// fail answers with 502. The error keeps x.com's code, so classifyUpstream acts
// on it as on any other route: 32 or 326 disables the account, 88 locks or
// disables it, 336 refreshes the queryIds; other codes leave the account alone.
func rawReplyError(op string, m map[string]any) error {
	errs, _ := m["errors"].([]any)
	if len(errs) == 0 || hasData(m["data"]) {
		return nil
	}
	first, _ := errs[0].(map[string]any)
	ext, _ := first["extensions"].(map[string]any)
	msg, _ := first["message"].(string)
	code, _ := first["code"].(float64)
	status := http.StatusOK
	if kind, _ := ext["kind"].(string); kind == "Permissions" {
		status = http.StatusForbidden
	}
	return &xapi.UpstreamError{Op: op, Status: status, Body: msg, Code: int(code), Msg: msg}
}

// hasData reports whether v holds any value other than empty objects, empty
// lists, nulls and __typename tags.
func hasData(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case map[string]any:
		for k, val := range t {
			if k != "__typename" && hasData(val) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(t, hasData)
	}
	return true
}
