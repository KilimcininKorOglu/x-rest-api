package xapi

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// usersByIDBody and tweetsByIDBody answer three ids in x.com's shape: the
// middle one is unknown and has an empty entry.
const (
	usersByIDBody = `{"data":{"users":[
  {"result":{"__typename":"User","rest_id":"2001","core":{"screen_name":"alice","name":"Alice Example"}}},
  {},
  {"result":{"__typename":"User","rest_id":"2003","core":{"screen_name":"carol","name":"Carol Example"}}}
]}}`
	tweetsByIDBody = `{"data":{"tweetResult":[
  {"result":{"__typename":"Tweet","rest_id":"3001","legacy":{"id_str":"3001","full_text":"first"}}},
  {},
  {"result":{"__typename":"Tweet","rest_id":"3003","legacy":{"id_str":"3003","full_text":"third"}}}
]}}`
)

// idLookups are the batch reads by id, each returning its result as text.
var idLookups = []struct {
	op, variable, body, want string
	call                     func(*XClient, []string) (string, error)
}{
	{"UsersByRestIds", "userIds", usersByIDBody, "[{2001 alice} {2003 carol}]",
		func(c *XClient, ids []string) (string, error) {
			got, err := c.IdentitiesByIDs(ids)
			return fmt.Sprint(got), err
		}},
	{"TweetResultsByRestIds", "tweetIds", tweetsByIDBody, "3001 first, 3003 third",
		func(c *XClient, ids []string) (string, error) {
			got, err := c.TweetsByIDs(ids)
			parts := make([]string, 0, len(got))
			for _, tw := range got {
				parts = append(parts, tw.RestID+" "+tw.Text)
			}
			return strings.Join(parts, ", "), err
		}},
}

// sentIDs returns the id list variable of the only request x got.
func sentIDs(t *testing.T, x *scriptX, op, variable string) []string {
	t.Helper()
	if x.asked() != op {
		t.Fatalf("requests %q, want one %s", x.asked(), op)
	}
	var vars map[string]any
	decodeInto(t, x.reqs[0].URL.Query().Get("variables"), &vars)
	ids := make([]string, 0, maxBatchIDs)
	for _, id := range asSlice(vars[variable]) {
		ids = append(ids, asString(id))
	}
	return ids
}

// TestLookupsByIDCostOneCall checks a batch read by id asks x.com once for all
// ids, in the order given, and skips an id x.com does not know instead of
// failing the others or answering an empty record for it.
func TestLookupsByIDCostOneCall(t *testing.T) {
	for _, l := range idLookups {
		x := &scriptX{replies: map[string][]scriptReply{l.op: answers(l.body)}}
		got, err := l.call(x.client(), []string{"1", "2", "3"})
		if err != nil {
			t.Fatalf("%s: %v", l.op, err)
		}
		checkFields(t, []fieldCheck{
			{l.op + " sent", strings.Join(sentIDs(t, x, l.op, l.variable), ","), "1,2,3"},
			{l.op + " result", got, l.want},
		})
	}
}

// TestLookupsByIDSendAtMostAHundred checks a longer list is cut to the 100 ids
// x.com takes in one batch, because x.com refuses a larger one as a whole.
func TestLookupsByIDSendAtMostAHundred(t *testing.T) {
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	for _, l := range idLookups {
		x := &scriptX{replies: map[string][]scriptReply{l.op: answers(l.body)}}
		if _, err := l.call(x.client(), ids); err != nil {
			t.Fatalf("%s: %v", l.op, err)
		}
		sent := sentIDs(t, x, l.op, l.variable)
		checkFields(t, []fieldCheck{
			{l.op + " sent", len(sent), 100},
			{l.op + " last sent", sent[len(sent)-1], "100"},
		})
	}
}

// TestLookupsByIDReportARefusal checks a refused batch is an error, not an
// empty list, which would read as "none of these exist".
func TestLookupsByIDReportARefusal(t *testing.T) {
	for _, l := range idLookups {
		x := &scriptX{replies: map[string][]scriptReply{l.op: {{429, `Rate limit exceeded`}}}}
		if got, err := l.call(x.client(), []string{"1"}); err == nil {
			t.Errorf("%s: %q without an error, want x.com's refusal", l.op, got)
		}
	}
}
