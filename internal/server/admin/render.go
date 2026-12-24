package admin

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"x-rest-api/internal/httpcache"
)

//go:embed templates/layout.html templates/pages/*.html static/*
var assets embed.FS

var funcMap = template.FuncMap{
	"statusClass": statusClass,
	"did":         derefID,
	"deref":       derefInt,
	"asset":       assetURL,
	"clock":       func(t time.Time) string { return t.Local().Format("15:04:05") },
	"hhmm":        func(t time.Time) string { return t.Local().Format("15:04") },
	"day":         func(t time.Time) string { return t.Local().Format("2006-01-02") },
	"iso":         func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"plus":        func(a, b int) int { return a + b },
	"minus":       func(a, b int) int { return a - b },
	"urlParts":    urlParts,
	"opParts":     opParts,
}

// opParts splits an operation name into its words: before a capital that
// follows a lowercase letter, and after an underscore, so
// "moderatorsSliceTimeline_Query" gives moderators, Slice, Timeline_, Query.
// The templates write <wbr> after every piece, so a long name wraps between
// its words instead of holding a wide column or breaking inside a word.
func opParts(op string) []string {
	var out []string
	start := 0
	for i := 1; i < len(op); i++ {
		camel := op[i] >= 'A' && op[i] <= 'Z' && op[i-1] >= 'a' && op[i-1] <= 'z'
		if camel || op[i-1] == '_' {
			out = append(out, op[start:i])
			start = i
		}
	}
	return append(out, op[start:])
}

// urlParts splits a request path and its query into pieces that each end after
// a "/", "?" or "&". The templates write <wbr> after every piece, so a long
// path wraps at its separators instead of inside a word. The pieces stay
// plain strings, so html/template escapes each one: the path comes from API
// callers.
func urlParts(path, query string) []string {
	s := path
	if query != "" {
		s += "?" + query
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '/' || s[i] == '?' || s[i] == '&' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// assetURL returns a panel asset path carrying a content hash, so a browser
// fetches the rebuilt file instead of replaying its cached copy.
func assetURL(name string) string {
	return httpcache.AssetURL(assets, "static/"+name, "/admin/static/"+name)
}

// noStore marks a response uncacheable. The panel serves operator data behind a
// session cookie, so no cache may keep any of it.
var noStore = httpcache.NoStoreMiddleware

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	default:
		return "2xx"
	}
}

func derefID(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// render executes the layout with one page template.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	base := h.baseData(w, r, data)
	t, err := template.New("").Funcs(funcMap).ParseFS(assets, "templates/layout.html", "templates/pages/"+page+".html")
	if err != nil {
		fail(w, r, err)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", base); err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", htmlContentType)
	sendPage(w, &buf, page)
}

// htmlContentType is the type of every page and page part.
const htmlContentType = "text/html; charset=utf-8"

// sendPage writes a rendered page. The status line goes out with the first
// byte, so a failed write can only be logged.
func sendPage(w io.Writer, buf *bytes.Buffer, page string) {
	if _, err := buf.WriteTo(w); err != nil {
		log.Printf("admin: write %s page: %v", page, err)
	}
}

// renderPartial executes a single named template (for htmx swaps).
func (h *Handler) renderPartial(w http.ResponseWriter, r *http.Request, page, define string, data map[string]any) {
	t, err := template.New("").Funcs(funcMap).ParseFS(assets, "templates/pages/"+page+".html")
	if err != nil {
		fail(w, r, err)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, define, data); err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", htmlContentType)
	sendPage(w, &buf, page)
}

// baseData merges page data with layout defaults and a one-shot flash message.
func (h *Handler) baseData(w http.ResponseWriter, r *http.Request, data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	if _, ok := data["Nav"]; !ok {
		data["Nav"] = true
	}
	if _, ok := data["Title"]; !ok {
		data["Title"] = "Admin"
	}
	if f := readFlash(w, r); f != nil {
		data["Flash"] = f
	}
	data["CSRF"] = h.csrfToken(w, r)
	return data
}

// secureCookie reports whether admin cookies should carry the Secure flag: true
// when the request arrived over TLS directly or through a TLS-terminating proxy
// (X-Forwarded-Proto: https), so the panel still works on plain HTTP in dev.
func secureCookie(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// setFlash stores a one-shot message in a cookie (type is "ok" or "err").
func setFlash(w http.ResponseWriter, r *http.Request, typ, msg string) {
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{
		Name: "flash", Value: typ + "|" + msg, Path: "/admin",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r),
	})
}

// readFlash reads and clears the flash cookie.
func readFlash(w http.ResponseWriter, r *http.Request) map[string]string {
	c, err := r.Cookie("flash")
	if err != nil || c.Value == "" {
		return nil
	}
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{Name: "flash", Value: "", Path: "/admin", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	typ, msg, ok := splitFlash(c.Value)
	if !ok {
		return nil
	}
	return map[string]string{"Type": typ, "Msg": msg}
}

func splitFlash(v string) (typ, msg string, ok bool) {
	for i := 0; i < len(v); i++ {
		if v[i] == '|' {
			return v[:i], v[i+1:], true
		}
	}
	return "", "", false
}
