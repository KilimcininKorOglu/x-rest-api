package xapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

const sentDMReply = `{"event":{"message":{"conversation_id":"40-50","message_data":{"id":"60","sender_id":"40","recipient_id":"50","text":"hi","time":"1700000000000"}}}}`

// dmFake answers dm/permissions with perm and dm/new2 with sent, and records
// every request.
type dmFake struct {
	tls_client.HttpClient
	perm, sent string
	paths      []string
	bodies     []string
}

func (d *dmFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	var b []byte
	if req.Body != nil {
		var err error
		if b, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
	}
	d.paths = append(d.paths, req.URL.Path)
	d.bodies = append(d.bodies, string(b))
	body := d.sent
	if strings.HasSuffix(req.URL.Path, "/dm/permissions.json") {
		body = d.perm
	}
	return &fhttp.Response{StatusCode: http.StatusOK, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func dmXClient(d *dmFake) *XClient {
	return NewClientFor(NewSessionWithClient(d, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// canDM is a dm/permissions reply answering for one user id.
func canDM(id string, can bool, code int) string {
	return fmt.Sprintf(`{"permissions":{"id_keys":{%q:{"can_dm":%t,"error_code":%d}}}}`, id, can, code)
}

// jsonBody decodes a JSON request body.
func jsonBody(t *testing.T, s string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(s), &body); err != nil {
		t.Fatalf("body %q: %v", s, err)
	}
	return body
}

// TestSendDMToUserAsksThenSends checks the web client's order: dm/permissions
// for the user first, then dm/new2 with recipient_ids and no conversation id.
func TestSendDMToUserAsksThenSends(t *testing.T) {
	d := &dmFake{perm: canDM("50", true, 0), sent: sentDMReply}
	dm, err := dmXClient(d).SendDirectMessageToUser("50", "hi")
	if err != nil {
		t.Fatalf("SendDirectMessageToUser: %v", err)
	}
	if len(d.paths) != 2 || !strings.HasSuffix(d.paths[0], "/dm/permissions.json") || !strings.HasSuffix(d.paths[1], "/dm/new2.json") {
		t.Fatalf("requests %v; want dm/permissions.json then dm/new2.json", d.paths)
	}
	body := jsonBody(t, d.bodies[1])
	_, hasConv := body["conversation_id"]
	if body["recipient_ids"] != "50" || body["text"] != "hi" || hasConv {
		t.Errorf("send body %v; want recipient_ids \"50\", text \"hi\" and no conversation_id", body)
	}
	if dm.ID != "60" || dm.RecipientID != "50" {
		t.Errorf("message %+v; want id 60 to 50", dm)
	}
}

// TestSendDMToUserRefusalSendsNothing checks a refusal from dm/permissions,
// or a reply that does not answer for the asked user, stops before dm/new2.
// A reply with no answer is no refusal by the user, so it is neither
// ErrDMRefused nor ErrUserNotFound.
func TestSendDMToUserRefusalSendsNothing(t *testing.T) {
	cases := []struct {
		label, perm string
		want        error
	}{
		{"refuses DMs", canDM("50", false, 349), ErrDMRefused},
		{"no account", canDM("50", false, 108), ErrUserNotFound},
		{"answer for another user", canDM("51", true, 0), nil},
		{"no answer", `{"permissions":{"id_keys":{}}}`, nil},
	}
	for _, c := range cases {
		d := &dmFake{perm: c.perm, sent: sentDMReply}
		_, err := dmXClient(d).SendDirectMessageToUser("50", "hi")
		if !refusedAs(err, c.want) || len(d.paths) != 1 {
			t.Errorf("%s: error %v after %d requests; want %v and no send", c.label, err, len(d.paths), c.want)
		}
	}
}

// refusedAs reports whether err is want, or, for a nil want, an error that is
// neither a refusal nor a missing user.
func refusedAs(err, want error) bool {
	if want != nil {
		return errors.Is(err, want)
	}
	return err != nil && !errors.Is(err, ErrDMRefused) && !errors.Is(err, ErrUserNotFound)
}

// TestSendDMToUserRefusedCodeIsKept checks the refusal names x.com's code.
func TestSendDMToUserRefusedCodeIsKept(t *testing.T) {
	d := &dmFake{perm: canDM("50", false, 349), sent: sentDMReply}
	if _, err := dmXClient(d).SendDirectMessageToUser("50", "hi"); err == nil || !strings.Contains(err.Error(), "349") {
		t.Errorf("error %v; want it to carry code 349", err)
	}
}

// TestSendDMToUserRefusesBadIDs checks a user id that is not a plain number
// gets ErrBadInput before any request.
func TestSendDMToUserRefusesBadIDs(t *testing.T) {
	for _, id := range []string{"", "abc", "-50", "50/../1", "50,51"} {
		d := &dmFake{perm: canDM(id, true, 0), sent: sentDMReply}
		if _, err := dmXClient(d).SendDirectMessageToUser(id, "hi"); !errors.Is(err, ErrBadInput) || len(d.paths) != 0 {
			t.Errorf("id %q: error %v after %d requests; want ErrBadInput and none", id, err, len(d.paths))
		}
	}
}

// TestSendDirectMessageKeepsTheConversationBody checks a send into a
// conversation still names it, with recipient_ids false, and asks nothing first.
func TestSendDirectMessageKeepsTheConversationBody(t *testing.T) {
	d := &dmFake{sent: sentDMReply}
	if _, err := dmXClient(d).SendDirectMessage("40-50", "hi"); err != nil {
		t.Fatalf("SendDirectMessage: %v", err)
	}
	if len(d.bodies) != 1 {
		t.Fatalf("%d requests, want 1", len(d.bodies))
	}
	if body := jsonBody(t, d.bodies[0]); body["conversation_id"] != "40-50" || body["recipient_ids"] != false || body["text"] != "hi" {
		t.Errorf("send body %v; want conversation_id 40-50, recipient_ids false, text hi", body)
	}
}
