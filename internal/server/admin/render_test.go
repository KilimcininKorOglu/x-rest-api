package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"x-rest-api/internal/store"
)

// seededStore is signedInStore plus one row of everything a page lists: a lock
// on the account, an API key, a request log row and a query-id override. Pages
// render their row templates only when a row exists, so a template error inside
// a range loop shows only with data.
// seededFeedHash stands for the SHA-256 of the seeded feed's address.
const seededFeedHash = "feed-hash-0001"

func seededStore(t *testing.T) *store.Store {
	t.Helper()
	st, accID := signedInStore(t)
	if err := st.LockAccountOp(accID, "SearchTimeline", time.Now().Add(10*time.Minute)); err != nil {
		t.Fatalf("LockAccountOp: %v", err)
	}
	keyID, err := st.CreateAPIKey("reader", "k-0001", false, &accID)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if _, err := st.CreateFeed(keyID, seededFeedHash, "user", "example_user", 20); err != nil {
		t.Fatalf("CreateFeed: %v", err)
	}
	upstream := 429
	if err := st.InsertLog(store.RequestLog{
		TS: time.Now(), AccountID: &accID, Method: http.MethodGet, Path: "/v1/users/example_user",
		Status: 503, DurationMS: 12, UpstreamStatus: &upstream, Error: "rate limited", RemoteIP: "192.0.2.10",
	}); err != nil {
		t.Fatalf("InsertLog: %v", err)
	}
	if err := st.SaveManifest(map[string]string{"UserByScreenName": "q-0001"}, nil); err != nil {
		t.Fatalf("SaveManifest: %v", err)
	}
	if err := st.RecordAudit(store.AuditEntry{Admin: "example_admin", Action: "account added", Target: "@example_user"}); err != nil {
		t.Fatalf("RecordAudit: %v", err)
	}
	return st
}

// TestExpiredSessionRedirectsHtmxRequests checks a partial refresh from a
// browser whose session ended is told to navigate to the sign-in page with
// HX-Redirect (htmx 2 docs: response headers are not processed on 3xx), and
// not given a 302 whose target htmx would swap into the table. A plain
// navigation still gets the 302.
func TestExpiredSessionRedirectsHtmxRequests(t *testing.T) {
	st, _ := signedInStore(t)
	h := New(st, nil, nil, nil)
	expired := &http.Cookie{Name: sessionCookie, Value: "no-such-session"}

	req := httptest.NewRequest(http.MethodGet, "/logs/table", nil)
	req.Header.Set("HX-Request", "true")
	req.AddCookie(expired)
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, req)

	if rec.Code >= 300 && rec.Code < 400 {
		t.Errorf("htmx request got %d; htmx ignores headers on 3xx", rec.Code)
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/admin/login" {
		t.Errorf("HX-Redirect = %q, want /admin/login", got)
	}
	if strings.Contains(rec.Body.String(), "<form") {
		t.Error("htmx response carries a page with a form; it would be swapped into the table")
	}

	plain := httptest.NewRequest(http.MethodGet, "/logs", nil)
	plain.AddCookie(expired)
	rec = httptest.NewRecorder()
	h.Router().ServeHTTP(rec, plain)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/login" {
		t.Errorf("plain request: status %d Location %q, want 302 to /admin/login", rec.Code, rec.Header().Get("Location"))
	}
}

// get serves one GET through the router with the given cookie and headers.
func get(h *Handler, path string, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(cookie)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, req)
	return rec
}

// TestRailmapPartialRefreshesItself checks the 30-second refresh target. htmx
// swaps it with outerHTML, so the reply must carry the same element with its
// own hx-get, or the map refreshes once and then freezes. It is a fragment: a
// full page or a form would be pasted inside the dashboard. An expired session
// gets HX-Redirect, like every other htmx request.
func TestRailmapPartialRefreshesItself(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)

	rec := get(h, "/railmap", &http.Cookie{Name: sessionCookie, Value: sessionA}, map[string]string{"HX-Request": "true"})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`id="pool"`, `hx-get="/admin/railmap"`, `hx-swap="outerHTML"`, "Search<wbr>Timeline", `href="/admin/accounts#account-`} {
		if !strings.Contains(body, want) {
			t.Errorf("partial lacks %s", want)
		}
	}
	for _, bad := range []string{"<html", "<nav", "<form"} {
		if strings.Contains(body, bad) {
			t.Errorf("partial carries %s; it is swapped into the dashboard", bad)
		}
	}

	expired := get(h, "/railmap", &http.Cookie{Name: sessionCookie, Value: "no-such-session"}, map[string]string{"HX-Request": "true"})
	if got := expired.Header().Get("HX-Redirect"); got != "/admin/login" || expired.Code != http.StatusUnauthorized {
		t.Errorf("expired session: status %d HX-Redirect %q, want 401 and /admin/login", expired.Code, got)
	}
}

// TestMapStationsLinkToAccountRows checks a station on the map leads to its
// account's row on the Accounts page, where Test, Enable and Disable live.
func TestMapStationsLinkToAccountRows(t *testing.T) {
	st, accID := signedInStore(t)
	h := New(st, nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	anchor := fmt.Sprintf("account-%d", accID)

	if body := get(h, "/", cookie, nil).Body.String(); !strings.Contains(body, `href="/admin/accounts#`+anchor+`"`) {
		t.Errorf("dashboard has no station link to #%s", anchor)
	}
	if body := get(h, "/accounts", cookie, nil).Body.String(); !strings.Contains(body, `id="`+anchor+`"`) {
		t.Errorf("accounts page has no row with id %s", anchor)
	}
}

// TestAccountsPageBarsShareOneScale checks the Accounts page draws lock bars on
// the same scale as the map: the longest lock rounded up to 15 minutes. A 16-
// and a 30-minute lock share a 30-minute scale, so their bars are 16/30 (53)
// and full (100); a page clamped at 15 minutes would draw both full.
func TestAccountsPageBarsShareOneScale(t *testing.T) {
	st, accID := signedInStore(t)
	other, err := st.CreateAccount("example_user2", "token-2", "ct0-2", true)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	now := time.Now()
	if err := st.LockAccountOp(accID, "SearchTimeline", now.Add(16*time.Minute)); err != nil {
		t.Fatalf("LockAccountOp: %v", err)
	}
	if err := st.LockAccountOp(other, "UserTweets", now.Add(30*time.Minute)); err != nil {
		t.Fatalf("LockAccountOp: %v", err)
	}
	h := New(st, nil, nil, nil)

	body := get(h, "/accounts", &http.Cookie{Name: sessionCookie, Value: sessionA}, nil).Body.String()

	for _, want := range []string{`<rect width="53" height="4"/>`, `<rect width="100" height="4"/>`} {
		if !strings.Contains(body, want) {
			t.Errorf("accounts page lacks bar %s", want)
		}
	}
}

// TestDeleteAsksWithoutJavaScript checks deleting an account or a key asks
// first even with JavaScript off: every delete form is a popover that a
// Delete button opens (popovertarget, an HTML feature), so the delete button
// shows only after that step, and no inline on* handler is left, because a
// browser without JavaScript ignores it and posts the delete at once.
func TestDeleteAsksWithoutJavaScript(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	for _, path := range []string{"/accounts", "/keys", "/feeds"} {
		t.Run(path, func(t *testing.T) {
			doc, err := html.Parse(strings.NewReader(get(h, path, cookie, nil).Body.String()))
			if err != nil {
				t.Fatalf("parse page: %v", err)
			}
			if got := inlineHandlers(doc); len(got) > 0 {
				t.Errorf("inline handlers %v; they do nothing without JavaScript", got)
			}
			guarded, bare := deleteForms(doc)
			if guarded+bare == 0 {
				t.Fatal("no delete form; the seeded store holds an account and a key")
			}
			if bare > 0 {
				t.Errorf("%d delete forms not behind a popover confirm step", bare)
			}
		})
	}
}

// inlineHandlers lists every on* attribute in doc, such as onsubmit.
func inlineHandlers(doc *html.Node) []string {
	var out []string
	for n := range doc.Descendants() {
		for _, a := range n.Attr {
			if strings.HasPrefix(a.Key, "on") {
				out = append(out, n.Data+"."+a.Key)
			}
		}
	}
	return out
}

// deleteForms counts the forms posting to a /delete action that are a popover
// some button opens (guarded) and those that are not (bare).
func deleteForms(doc *html.Node) (guarded, bare int) {
	openers := popoverOpeners(doc)
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "form" || !strings.HasSuffix(attrOf(n, "action"), "/delete") {
			continue
		}
		if hasAttr(n, "popover") && openers[attrOf(n, "id")] {
			guarded++
		} else {
			bare++
		}
	}
	return guarded, bare
}

// popoverOpeners maps each popover id to whether a button opens it: a button
// naming it in popovertarget whose action is not "hide".
func popoverOpeners(doc *html.Node) map[string]bool {
	out := map[string]bool{}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "button" || !hasAttr(n, "popovertarget") {
			continue
		}
		if attrOf(n, "popovertargetaction") != "hide" {
			out[attrOf(n, "popovertarget")] = true
		}
	}
	return out
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// TestLogPageFindsARequestByItsID checks the operator finds the request of a
// caller that reports the X-Request-Id of a failed reply.
func TestLogPageFindsARequestByItsID(t *testing.T) {
	st, _ := signedInStore(t)
	for id, path := range map[string]string{"0123456789abcdef": "/v1/reported", "fedcba9876543210": "/v1/other"} {
		if err := st.InsertLog(store.RequestLog{Method: http.MethodGet, Path: path, Status: 500, RequestID: id}); err != nil {
			t.Fatalf("InsertLog: %v", err)
		}
	}
	rec := get(New(st, nil, nil, nil), "/logs/table?path=0123456789abcdef", &http.Cookie{Name: sessionCookie, Value: sessionA}, nil)
	body := rec.Body.String()
	if !strings.Contains(body, "</span>0123456789abcdef</span>") || !strings.Contains(body, "reported") || strings.Contains(body, "other") {
		t.Errorf("status %d, body %s; want only the reported request and its id", rec.Code, body)
	}
}

// TestRequestPathsBreakAtSeparators checks a logged request breaks only after
// a "/", "?" or "&", never inside a word such as "tweets", on the dashboard,
// the request log and its htmx table. The path and query come from API
// callers and the error from x.com, so hostile values must still render as
// escaped text: no live <script> or <img>, and a literal <wbr> in the path
// shows as text, not as a break.
func TestRequestPathsBreakAtSeparators(t *testing.T) {
	st, accID := signedInStore(t)
	for _, l := range []store.RequestLog{
		{Path: "/v1/users/example_user/tweets", Query: "count=20&cursor=abc"},
		{Path: `/v1/<script>alert(1)</script>"<wbr>x`, Error: `<img src=x onerror=alert(1)>`},
	} {
		l.TS, l.AccountID, l.Method, l.Status = time.Now(), &accID, http.MethodGet, 200
		if err := st.InsertLog(l); err != nil {
			t.Fatalf("InsertLog: %v", err)
		}
	}
	h := New(st, nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	pages := map[string]string{
		"/":           "users/<wbr>example_user/<wbr>tweets",
		"/logs":       "users/<wbr>example_user/<wbr>tweets?<wbr>count=20&amp;<wbr>cursor=abc",
		"/logs/table": "users/<wbr>example_user/<wbr>tweets?<wbr>count=20&amp;<wbr>cursor=abc",
	}
	for path, want := range pages {
		t.Run(path, func(t *testing.T) {
			rec := get(h, path, cookie, map[string]string{"HX-Request": "true"})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			assertRequestCell(t, path, want, rec.Body.String())
		})
	}
}

// assertRequestCell checks one page body from TestRequestPathsBreakAtSeparators:
// the request cell breaks at separators, the hostile path renders as escaped
// text, and, except on the dashboard, so does the hostile error from x.com.
func assertRequestCell(t *testing.T, path, want, body string) {
	t.Helper()
	if !strings.Contains(body, want) {
		t.Errorf("request cell lacks %q", want)
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, `"<wbr>x`) {
		t.Error("hostile path rendered as markup, not text")
	}
	if !strings.Contains(body, "&lt;wbr&gt;x") {
		t.Error("hostile path missing; its literal <wbr> must show escaped")
	}
	if path == "/" {
		return // the dashboard lists requests without their errors
	}
	if strings.Contains(body, "<img src=x") || !strings.Contains(body, "&lt;img src=x") {
		t.Error("hostile error from x.com not rendered as escaped text")
	}
}

// TestOperationNamesBreakBetweenWords checks a long operation name can wrap
// only between its words, on the map's line name and on Accounts: before a
// capital that follows a lowercase letter, and after an underscore. Unbroken,
// the longest names in ops.json hold the Accounts lock column wider than the
// narrowest panel that shows a table.
func TestOperationNamesBreakBetweenWords(t *testing.T) {
	st, accID := signedInStore(t)
	until := time.Now().Add(10 * time.Minute)
	for _, op := range []string{"UserBusinessProfileTeamTimeline", "moderatorsSliceTimeline_Query"} {
		if err := st.LockAccountOp(accID, op, until); err != nil {
			t.Fatalf("LockAccountOp: %v", err)
		}
	}
	h := New(st, nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	want := []string{
		"User<wbr>Business<wbr>Profile<wbr>Team<wbr>Timeline",
		"moderators<wbr>Slice<wbr>Timeline_<wbr>Query",
	}
	for _, path := range []string{"/", "/accounts"} {
		body := get(h, path, cookie, nil).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s lacks %q", path, w)
			}
		}
	}
}

// TestTimestampsShowTimeOverDate checks every page writes a timestamp in one
// shape, the time with the date on a muted line under it, so the columns of
// the panel's tables line up alike and none is held wide by a one-line stamp.
func TestTimestampsShowTimeOverDate(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	stacked := regexp.MustCompile(`\d{2}:\d{2}:\d{2}<span class="sub">\d{4}-\d{2}-\d{2}</span>`)
	oneLine := regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}`)
	for _, path := range []string{"/", "/logs", "/audit", "/query-ids"} {
		body := get(h, path, cookie, nil).Body.String()
		if !stacked.MatchString(body) {
			t.Errorf("%s has no time over a date", path)
		}
		if s := oneLine.FindString(body); s != "" {
			t.Errorf("%s writes a one-line timestamp %q", path, s)
		}
	}
}

// TestHollowStationIconsTakeTheRowGround checks the open part of a locked,
// capped or disabled station icon reads as empty wherever the icon sits: its
// circle takes no fixed fill but the --st-hole ground, and every table row
// state that tints the row background sets --st-hole to that same colour.
// A fixed white fill shows as a white disc on a hovered or linked row.
func TestHollowStationIconsTakeTheRowGround(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	doc, err := html.Parse(strings.NewReader(get(h, "/accounts", cookie, nil).Body.String()))
	if err != nil {
		t.Fatalf("parse page: %v", err)
	}
	for _, id := range []string{"st-locked", "st-capped", "st-disabled"} {
		c := symbolCircle(doc, id)
		if c == nil {
			t.Errorf("symbol %s has no circle", id)
			continue
		}
		if hasAttr(c, "fill") || attrOf(c, "class") != "st-hole" {
			t.Errorf("%s circle: fill %q, class %q; want no fill and class st-hole", id, attrOf(c, "fill"), attrOf(c, "class"))
		}
	}
	css, err := assets.ReadFile("static/styles.css")
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	assertRowGroundsMatch(t, string(css))
}

// symbolCircle returns the first circle of the SVG symbol with the given id.
func symbolCircle(doc *html.Node, id string) *html.Node {
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "circle" && n.Parent != nil && attrOf(n.Parent, "id") == id {
			return n
		}
	}
	return nil
}

// assertRowGroundsMatch checks every tbody row hover or target rule that sets a
// background also sets --st-hole to it (a transparent row falls back to the
// panel surface).
func assertRowGroundsMatch(t *testing.T, css string) {
	t.Helper()
	rules := regexp.MustCompile(`tbody tr:(?:hover|target) \{([^}]*)\}`).FindAllStringSubmatch(css, -1)
	if len(rules) == 0 {
		t.Fatal("no tbody row hover or target rule")
	}
	bg := regexp.MustCompile(`background:\s*([^;]+);`)
	hole := regexp.MustCompile(`--st-hole:\s*([^;]+);`)
	for _, r := range rules {
		b, o := bg.FindStringSubmatch(r[1]), hole.FindStringSubmatch(r[1])
		if b == nil {
			continue
		}
		want := b[1]
		if want == "transparent" {
			want = "var(--surface)"
		}
		if o == nil || o[1] != want {
			t.Errorf("rule {%s}: --st-hole must be %s", strings.TrimSpace(r[1]), want)
		}
	}
}

// TestPagesRenderEveryPostFormWithSessionToken renders every signed-in page
// with data and checks each POST form carries this session's CSRF token. A
// form without it is refused by csrfGuard, so the button it holds would
// silently stop working.
func TestPagesRenderEveryPostFormWithSessionToken(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	tokenInput := `name="csrf" value="` + sessionCSRF(sessionA) + `"`
	for _, path := range []string{"/", "/accounts", "/keys", "/feeds", "/logs", "/audit", "/query-ids", "/settings"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionA})
			rec := httptest.NewRecorder()

			h.Router().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			body := rec.Body.String()
			forms := strings.Count(body, `method="post"`)
			tokens := strings.Count(body, tokenInput)
			if forms == 0 {
				t.Fatal("page has no POST form; the sign-out form is on every signed-in page")
			}
			if tokens != forms {
				t.Errorf("%d POST forms but %d carry the session's CSRF token", forms, tokens)
			}
		})
	}
}
