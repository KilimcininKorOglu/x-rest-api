package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

const dmUserURL = "/v1/dm/users/50/messages"

// dmPermFake answers dm/permissions with perm and dm/new2 with sendStatus and
// send, and counts the requests to each.
type dmPermFake struct {
	tls_client.HttpClient
	perm, send        string
	sendStatus        int
	permCalls, sendTo int
}

func (d *dmPermFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	status, body := d.sendStatus, d.send
	if strings.HasSuffix(req.URL.Path, "/dm/permissions.json") {
		d.permCalls++
		status, body = http.StatusOK, d.perm
	} else {
		d.sendTo++
	}
	return &fhttp.Response{StatusCode: status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func permReply(can bool, code int) string {
	return fmt.Sprintf(`{"permissions":{"id_keys":{"50":{"can_dm":%t,"error_code":%d}}}}`, can, code)
}

const dmSent = `{"event":{"message":{"conversation_id":"40-50","message_data":{"id":"60","sender_id":"40","recipient_id":"50","text":"hi","time":"1700000000000"}}}}`

// TestSendDMToUserRoute checks POST /v1/dm/users/{userId}/messages asks x.com
// first and sends once when the user takes the account's messages.
func TestSendDMToUserRoute(t *testing.T) {
	d := &dmPermFake{perm: permReply(true, 0), send: dmSent, sendStatus: http.StatusOK}
	s := statusServer(t, d)
	w := sendWrite(t, s, http.MethodPost, dmUserURL, `{"text":"hi"}`)
	if w.Code != http.StatusCreated || d.permCalls != 1 || d.sendTo != 1 || !strings.Contains(w.Body.String(), `"id":"60"`) {
		t.Errorf("status %d, %d permission and %d send calls, body %s; want 201, one each and message 60", w.Code, d.permCalls, d.sendTo, w.Body)
	}
}

// TestSendDMToUserRefusals checks the answers that send nothing: x.com
// refusing the user (403) or having no account for the id (404), and a send
// x.com refuses with 403 code 349 after a yes. None locks or disables the
// account.
func TestSendDMToUserRefusals(t *testing.T) {
	cases := []struct {
		label, perm string
		sendStatus  int
		want, sends int
	}{
		{"refuses DMs", permReply(false, 349), http.StatusOK, http.StatusForbidden, 0},
		{"no account", permReply(false, 108), http.StatusOK, http.StatusNotFound, 0},
		{"send refused", permReply(true, 0), http.StatusForbidden, http.StatusForbidden, 1},
	}
	for _, c := range cases {
		d := &dmPermFake{perm: c.perm, send: `{"errors":[{"code":349,"message":"You cannot send messages to this user."}]}`, sendStatus: c.sendStatus}
		s := statusServer(t, d)
		if w := sendWrite(t, s, http.MethodPost, dmUserURL, `{"text":"hi"}`); w.Code != c.want || d.sendTo != c.sends {
			t.Errorf("%s: status %d after %d sends; want %d after %d", c.label, w.Code, d.sendTo, c.want, c.sends)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, c.label)
	}
}

// TestSendDMToUserRefusesBadRequests checks a non-numeric user id and a blank
// text get 400 before any x.com call, with a write key and a read-only key
// alike, and a valid request with a read-only key gets 403 and no call.
func TestSendDMToUserRefusesBadRequests(t *testing.T) {
	bad := []struct{ url, body string }{
		{"/v1/dm/users/abc/messages", `{"text":"hi"}`},
		{"/v1/dm/users/-50/messages", `{"text":"hi"}`},
		{"/v1/dm/users/99999999999999999999/messages", `{"text":"hi"}`},
		{dmUserURL, `{"text":""}`},
		{dmUserURL, `{}`},
	}
	for _, b := range bad {
		d := &dmPermFake{perm: permReply(true, 0), send: dmSent, sendStatus: http.StatusOK}
		s := statusServer(t, d)
		if w := sendWrite(t, s, http.MethodPost, b.url, b.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: status %d; want 400", b.url, b.body, w.Code)
		}
		if w := sendReadOnlyMethod(s, http.MethodPost, b.url, b.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s with a read-only key: status %d; want 400", b.url, b.body, w.Code)
		}
		if d.permCalls+d.sendTo != 0 {
			t.Errorf("%s %s: %d x.com calls; want none", b.url, b.body, d.permCalls+d.sendTo)
		}
		assertAccountUntouched(t, s)
	}
	d := &dmPermFake{perm: permReply(true, 0), send: dmSent, sendStatus: http.StatusOK}
	s := statusServer(t, d)
	if w := sendReadOnlyMethod(s, http.MethodPost, dmUserURL, `{"text":"hi"}`); w.Code != http.StatusForbidden || d.permCalls+d.sendTo != 0 {
		t.Errorf("read-only key: status %d after %d calls; want 403 and none", w.Code, d.permCalls+d.sendTo)
	}
}
