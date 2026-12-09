package xapi

import (
	"errors"
	"io"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// refusedSearchReply keeps the shape of a captured refused search: HTTP 200, an
// emptied search_timeline and an "Internal server error" pointing into it.
const refusedSearchReply = `{"data":{"search_by_raw_query":{"search_timeline":{}}},"errors":[{"locations":[{"column":7,"line":4}],` +
	`"message":"Internal server error","path":["search_by_raw_query","search_timeline","timeline"]}]}`

func decodeSearch(t *testing.T, body string) (map[string]any, error) {
	t.Helper()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	payload, _, err := decodeGraphQL(resp, "SearchTimeline")
	return payload, err
}

// TestDecodeGraphQLReportsARefusedSearch checks the refusal comes back as a
// Refused upstream error for SearchTimeline, so the pool cools the account for
// search instead of answering an empty result.
func TestDecodeGraphQLReportsARefusedSearch(t *testing.T) {
	payload, err := decodeSearch(t, refusedSearchReply)
	up, ok := errors.AsType[*UpstreamError](err)
	if !ok || payload != nil {
		t.Fatalf("got payload %v, err %v; want an UpstreamError", payload, err)
	}
	if !up.Refused || up.Op != "SearchTimeline" || up.Code != 0 || up.Msg != "Internal server error" {
		t.Errorf("got refused %v op %q code %d msg %q; want true, SearchTimeline, 0, Internal server error",
			up.Refused, up.Op, up.Code, up.Msg)
	}
}

// invalidSearchReply keeps the shape x.com sends for a query with no search term
// (measured for "", "OR" and "-" on the Community post search): HTTP 200, an
// emptied page and a Validation error pointing into it.
const invalidSearchReply = `{"data":{"search_by_raw_query":{"communities_posts_search_page":{}}},"errors":[{"code":214,` +
	`"extensions":{"code":214,"kind":"Validation","name":"BadRequestError","source":"Client"},"kind":"Validation",` +
	`"message":"BadRequest: SearchQueryParsingException(ERROR_EMPTY_QUERY)","name":"BadRequestError",` +
	`"path":["search_by_raw_query","communities_posts_search_page"],"source":"Client"}]}`

// TestDecodeGraphQLRejectsAnInvalidSearch checks a search x.com rejects as the
// caller's mistake comes back as ErrBadInput, not as a refusal that would cool
// the account for the op.
func TestDecodeGraphQLRejectsAnInvalidSearch(t *testing.T) {
	payload, err := decodeSearch(t, invalidSearchReply)
	if !errors.Is(err, ErrBadInput) || payload != nil {
		t.Fatalf("got payload %v, err %v; want ErrBadInput", payload, err)
	}
	if up, ok := errors.AsType[*UpstreamError](err); ok {
		t.Errorf("got UpstreamError %+v; want no upstream error", up)
	}
}

// TestDecodeGraphQLLeavesOtherValidationErrors checks the invalid-search rule
// stays on search: a Validation error outside search_by_raw_query keeps the
// handling it had, so it is not turned into a 400.
func TestDecodeGraphQLLeavesOtherValidationErrors(t *testing.T) {
	_, err := decodeSearch(t, `{"data":{"user":{}},"errors":[{"kind":"Validation","message":"BadRequest","path":["user"]}]}`)
	if errors.Is(err, ErrBadInput) {
		t.Errorf("got %v; want no ErrBadInput outside search", err)
	}
}

// TestDecodeGraphQLKeepsRealSearchResults checks an empty search with no error
// and a search that still carries a timeline stay results.
func TestDecodeGraphQLKeepsRealSearchResults(t *testing.T) {
	for name, body := range map[string]string{
		"no results": `{"data":{"search_by_raw_query":{"search_timeline":{"timeline":{"instructions":[]}}}}}`,
		"partial": `{"data":{"search_by_raw_query":{"search_timeline":{"timeline":{"instructions":[]}}}},` +
			`"errors":[{"message":"Internal server error","path":["search_by_raw_query","search_timeline","timeline"]}]}`,
		"partial community page": `{"data":{"search_by_raw_query":{"communities_posts_search_page":{"timeline":{"instructions":[]}}}},` +
			`"errors":[{"message":"Internal server error","path":["search_by_raw_query","communities_posts_search_page","timeline"]}]}`,
		"partial with a validation error": `{"data":{"search_by_raw_query":{"search_timeline":{"timeline":{"instructions":[` +
			`{"type":"TimelineClearCache"}]}}}},"errors":[{"kind":"Validation","message":"BadRequest",` +
			`"path":["search_by_raw_query","search_timeline"]}]}`,
	} {
		payload, err := decodeSearch(t, body)
		if err != nil || payload == nil {
			t.Errorf("%s: got payload %v, err %v; want the payload and no error", name, payload, err)
		}
	}
}
