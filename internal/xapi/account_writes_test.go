package xapi

import (
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// accountWrites are the writes to the account itself, each with the REST 1.1
// address and the form fields x.com takes for it.
var accountWrites = []struct {
	op   string
	call func(*XClient) error
	url  string
	form url.Values
}{
	{"ChangeUsername", func(c *XClient) error { return c.ChangeUsername("alice_new") },
		"https://x.com/i/api/1.1/account/settings.json", url.Values{"screen_name": {"alice_new"}}},
	{"UpdateProfileImage", func(c *XClient) error { return c.UpdateProfileImage("iVBO+/8=") },
		"https://x.com/i/api/1.1/account/update_profile_image.json", url.Values{"image": {"iVBO+/8="}}},
	{"UpdateProfileBanner", func(c *XClient) error { return c.UpdateProfileBanner("iVBO+/8=") },
		"https://x.com/i/api/1.1/account/update_profile_banner.json", url.Values{"banner": {"iVBO+/8="}}},
	{"ChangePassword", func(c *XClient) error { return c.ChangePassword("old&pass=1", "new+pass 2") },
		"https://x.com/i/api/i/account/change_password.json", url.Values{
			"current_password": {"old&pass=1"}, "password": {"new+pass 2"}, "password_confirmation": {"new+pass 2"}}},
	// A field that is not given stays as it is on x.com, so it must not be sent;
	// a field given empty is cleared.
	{"UpdateProfile", func(c *XClient) error { return c.UpdateProfile(new("Alice"), nil, nil, new("")) },
		"https://x.com/i/api/1.1/account/update_profile.json", url.Values{"name": {"Alice"}, "description": {""}}},
}

// TestAccountWritesSendTheirForm checks each write posts one form with exactly
// its own fields, and that characters with a meaning in a form ("&", "=", "+")
// reach x.com unchanged: a password or an image cut at one would be saved wrong.
func TestAccountWritesSendTheirForm(t *testing.T) {
	for _, w := range accountWrites {
		x := &hostFake{tweet: `{}`}
		if err := w.call(hostXClient(x)); err != nil {
			t.Errorf("%s: %v", w.op, err)
		}
		if len(x.reqs) != 1 {
			t.Fatalf("%s: %d requests, want 1", w.op, len(x.reqs))
		}
		form, err := url.ParseQuery(x.bodies[0])
		if err != nil {
			t.Fatalf("%s: parse form: %v", w.op, err)
		}
		if !reflect.DeepEqual(form, w.form) {
			t.Errorf("%s: form %v, want %v", w.op, form, w.form)
		}
		req := x.reqs[0]
		checkFields(t, []fieldCheck{
			{w.op + " method", req.Method, "POST"},
			{w.op + " url", req.URL.String(), w.url},
			{w.op + " content-type", strings.Join(req.Header["content-type"], ","), "application/x-www-form-urlencoded"},
		})
	}
}

// TestAccountWritesReportARefusal checks a write x.com refuses is an error that
// keeps x.com's status and names the write, and never repeats a password.
func TestAccountWritesReportARefusal(t *testing.T) {
	for _, w := range accountWrites {
		c := NewClientFor(NewSessionWithClient(&refusal{status: 429}, "pinned"), Account{AuthToken: "a", CT0: "b"})
		err := w.call(c)
		var up *UpstreamError
		if !errors.As(err, &up) {
			t.Errorf("%s: err %v, want an UpstreamError", w.op, err)
			continue
		}
		checkFields(t, []fieldCheck{
			{w.op + " status", up.Status, 429},
			{w.op + " op", up.Op, w.op},
			{w.op + " shows a password", strings.Contains(err.Error(), "pass=1") || strings.Contains(err.Error(), "pass 2"), false},
		})
	}
}
