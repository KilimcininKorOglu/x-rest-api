package xapi

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// The limits below were measured on x.com's media/metadata/create.json: 1000
// UTF-16 code units pass and 1001 fail with "Text field length must be <= 1000
// characters", an emoji counting as 2. An empty text gets 200 but leaves the
// old alt text in place, and a text of spaces is stored as unreadable alt
// text, so both are refused here.

// TestCheckAltTextTakesXLimit checks texts x.com stored pass the check.
func TestCheckAltTextTakesXLimit(t *testing.T) {
	ok := map[string]string{
		"1000 ASCII":            strings.Repeat("a", 1000),
		"1000 two-byte letters": strings.Repeat("ğ", 1000),
		"1000 CJK":              strings.Repeat("中", 1000),
		"500 emoji":             strings.Repeat("😀", 500),
		"500 combined accents":  strings.Repeat("é", 500),
		"one letter":            "x",
	}
	for name, text := range ok {
		if err := CheckAltText(text); err != nil {
			t.Errorf("%s: %v, want accepted", name, err)
		}
	}
}

// TestCheckAltTextRefusesWhatXRejects checks texts x.com refused or ignored
// fail the check with ErrBadInput.
func TestCheckAltTextRefusesWhatXRejects(t *testing.T) {
	bad := map[string]string{
		"empty":                "",
		"spaces":               "   ",
		"tab and newline":      "\t\n",
		"1001 ASCII":           strings.Repeat("a", 1001),
		"501 emoji":            strings.Repeat("😀", 501),
		"999 ASCII and emoji":  strings.Repeat("a", 999) + "😀",
		"501 combined accents": strings.Repeat("é", 501),
		"invalid UTF-8":        "ab\xffcd",
	}
	for name, text := range bad {
		if err := CheckAltText(text); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: err %v, want ErrBadInput", name, err)
		}
	}
}

// TestSetAltTextRefusesBeforeRequest checks a bad media id or text is refused
// before any request: the zero XClient has no session, so a request would
// panic instead of returning an error.
func TestSetAltTextRefusesBeforeRequest(t *testing.T) {
	cases := [][2]string{
		{"", "x"}, {"abc", "x"}, {"-1", "x"}, {"1 ", "x"}, {"1.5", "x"},
		{"9223372036854775808", "x"}, {"5", ""}, {"5", " "}, {"5", strings.Repeat("a", 1001)},
	}
	for _, c := range cases {
		if err := (&XClient{}).SetAltText(c[0], c[1]); !errors.Is(err, ErrBadInput) {
			t.Errorf("SetAltText(%q, %.10q): err %v, want ErrBadInput", c[0], c[1], err)
		}
	}
}

// altClient records one request and answers it with status and body.
type altClient struct {
	tls_client.HttpClient
	status int
	body   string
	reqs   []*http.Request
	bodies []string
}

func (a *altClient) Do(req *http.Request) (*http.Response, error) {
	b, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	a.reqs = append(a.reqs, req)
	a.bodies = append(a.bodies, string(b))
	return &http.Response{StatusCode: a.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(a.body))}, nil
}

func altXClient(fake *altClient) *XClient {
	return NewClientFor(NewSessionWithClient(fake, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// TestSetAltTextSendsTheEditorBody checks the request matches the web
// client's media editor: a JSON POST to media/metadata/create.json with the
// media id and the text under alt_text.
func TestSetAltTextSendsTheEditorBody(t *testing.T) {
	fake := &altClient{status: http.StatusOK}
	if err := altXClient(fake).SetAltText("5", "A gray square"); err != nil {
		t.Fatalf("SetAltText: %v", err)
	}
	if len(fake.reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(fake.reqs))
	}
	req := fake.reqs[0]
	if req.Method != http.MethodPost || req.URL.String() != "https://api.x.com/1.1/media/metadata/create.json" {
		t.Errorf("request %s %s, want POST to media/metadata/create.json", req.Method, req.URL)
	}
	if ct := req.Header["content-type"]; len(ct) != 1 || ct[0] != "application/json" {
		t.Errorf("content-type %v, want one application/json", ct)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(fake.bodies[0]), &got); err != nil {
		t.Fatalf("decode body %q: %v", fake.bodies[0], err)
	}
	want := map[string]any{"media_id": "5", "alt_text": map[string]any{"text": "A gray square"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body %v, want %v", got, want)
	}
}

// TestSetAltTextUnknownMediaIsNotFound checks x.com's 404 code 34 for a media
// id the account has no media under is ErrNotFound and no upstream error, and
// that other refusals keep x.com's status.
func TestSetAltTextUnknownMediaIsNotFound(t *testing.T) {
	fake := &altClient{status: http.StatusNotFound, body: `{"errors":[{"message":"Sorry, that page does not exist","code":34}]}`}
	err := altXClient(fake).SetAltText("1", "x")
	var up *UpstreamError
	if !errors.Is(err, ErrNotFound) || errors.As(err, &up) {
		t.Errorf("err %v, want ErrNotFound without an UpstreamError", err)
	}
	fake = &altClient{status: http.StatusBadRequest, body: `{"request":"/1.1/media/metadata/create.json","error":"media_id field must be a number."}`}
	err = altXClient(fake).SetAltText("1", "x")
	if !errors.As(err, &up) || up.Status != http.StatusBadRequest || errors.Is(err, ErrNotFound) {
		t.Errorf("err %v, want the upstream 400", err)
	}
}
