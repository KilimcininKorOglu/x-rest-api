// Package admin is the htmx admin panel served at /admin. Its first page draws
// the rotation pool as a transit map (railmap.go); the other pages manage every
// runtime setting: X.com accounts (cookies), API keys, request logs, query ids
// and global settings. Auth is a first-run setup page plus session cookies, and
// every POST carries a CSRF token (csrf.go).
package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"x-rest-api/internal/httpcache"
	"x-rest-api/internal/store"
)

const (
	sessionCookie = "admin_session"
	sessionTTL    = 12 * time.Hour
)

// Handler is the admin panel.
type Handler struct {
	st      *store.Store
	refresh func() (int, error) // refresh queryIds from the x.com bundle; returns count found
	// probe checks one account's cookies on demand. It returns the handle the
	// cookies identify and whether the check disabled the account.
	probe func(id int64) (string, bool, error)
	// verify resolves the handle a cookie pair belongs to before the account
	// exists, because the handle is the label a new account is stored under. It
	// goes through the proxy the account is added with.
	verify func(authToken, ct0, proxy string) (string, error)
	// accountDeleted is told the id of each account the panel deleted.
	accountDeleted func(id int64)
	setup          setupCode
	// guesses limits the password checks of the sign-in and the password form.
	guesses throttle
}

// New builds the admin handler. refresh triggers a live queryId refresh, probe
// runs an on-demand account health check, and verify reads the handle out of a
// cookie pair the operator submitted.
func New(st *store.Store, refresh func() (int, error), probe func(int64) (string, bool, error),
	verify func(string, string, string) (string, error)) *Handler {
	return &Handler{st: st, refresh: refresh, probe: probe, verify: verify, accountDeleted: func(int64) {}}
}

// OnAccountDeleted sets what runs after the panel deleted an account, so its
// connection and cookies leave memory with its row. Set it before serving.
func (h *Handler) OnAccountDeleted(fn func(id int64)) { h.accountDeleted = fn }

// Router returns the /admin subtree (mounted under /admin by the parent).
func (h *Handler) Router() http.Handler {
	r := chi.NewRouter()

	// The panel's own assets are cacheable; every page below is not, so the
	// static route sits outside the no-store group. Only the assets are
	// compressed, because a page holds its CSRF token (see httpcache.Compress).
	r.Handle("/static/*", httpcache.Compress(http.StripPrefix("/admin/static/", httpcache.FS(staticFS, httpcache.Asset))))
	r.NotFound(chi.Chain(noStore, h.requireAuth).HandlerFunc(h.unknownPage).ServeHTTP)

	r.Group(func(ar chi.Router) {
		// Every panel response is operator data behind a session cookie, and a
		// redirect here depends on the session, so none of it may be cached.
		ar.Use(noStore)
		// Every POST below changes state, so each must prove it came from a
		// panel page; see csrf.go.
		ar.Use(h.csrfGuard)

		getHead(ar, "/setup", h.setupForm)
		ar.Post("/setup", h.setupSubmit)
		getHead(ar, "/login", h.loginForm)
		ar.Post("/login", h.loginSubmit)
		// Logout is a POST: a GET could be fired by any image tag on any site.
		ar.Post("/logout", h.logout)

		ar.Group(func(pr chi.Router) {
			pr.Use(h.requireAuth)
			getHead(pr, "/", h.dashboard)
			getHead(pr, "/railmap", h.railmapPartial)
			getHead(pr, "/accounts", h.accountsPage)
			pr.Post("/accounts", h.accountCreate)
			pr.Post("/accounts/{id}/toggle", h.accountToggle)
			pr.Post("/accounts/{id}/test", h.accountTest)
			pr.Post("/accounts/{id}/proxy", h.accountProxy)
			pr.Post("/accounts/{id}/delete", h.accountDelete)
			getHead(pr, "/keys", h.keysPage)
			pr.Post("/keys", h.keyCreate)
			pr.Post("/keys/{id}/toggle", h.keyToggle)
			pr.Post("/keys/{id}/delete", h.keyDelete)
			getHead(pr, "/feeds", h.feedsPage)
			pr.Post("/feeds/{id}/delete", h.feedDelete)
			getHead(pr, "/logs", h.logsPage)
			getHead(pr, "/logs/table", h.logsTable)
			getHead(pr, "/audit", h.auditPage)
			getHead(pr, "/query-ids", h.queryIDsPage)
			pr.Post("/query-ids/refresh", h.queryIDsRefresh)
			getHead(pr, "/settings", h.settingsPage)
			pr.Post("/settings", h.settingsSave)
			pr.Post("/password", h.passwordChange)
			pr.Post("/sessions/end", h.sessionsEnd)
		})
	})
	return r
}

// unknownPage answers an address the panel does not have.
func (h *Handler) unknownPage(w http.ResponseWriter, r *http.Request) {
	h.renderStatus(w, r, http.StatusNotFound, "not-found", map[string]any{"Title": "Page not found", "Active": ""})
}

// getHead registers one handler for GET and HEAD together, because chi answers
// an unregistered HEAD with 405.
func getHead(r chi.Router, pattern string, h http.HandlerFunc) {
	r.Get(pattern, h)
	r.Head(pattern, h)
}

// requireAuth gates the panel: no admin -> setup; not signed in -> login.
func (h *Handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := h.st.CountAdmins()
		if err != nil {
			fail(w, r, err)
			return
		}
		if n == 0 {
			authRedirect(w, r, "/admin/setup")
			return
		}
		if !h.signedIn(r) {
			authRedirect(w, r, "/admin/login")
			return
		}
		u, err := h.currentAdmin(r)
		if err != nil {
			fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), adminNameKey{}, u.Username)))
	})
}

// authRedirect sends a browser that must sign in to url. An htmx request
// (a partial refresh) cannot use a 302: the browser follows it inside the XHR
// and htmx swaps the sign-in page into the table. htmx ignores response
// headers on 3xx, so it gets a 401 with HX-Redirect, which it acts on before
// any swap and which leaves the page untouched if it does not.
func authRedirect(w http.ResponseWriter, r *http.Request, url string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", url)
		http.Error(w, "sign-in required", http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

func (h *Handler) signedIn(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	_, ok := h.st.SessionAdminID(c.Value)
	return ok
}

// ---- setup ------------------------------------------------------------------ //

func (h *Handler) setupForm(w http.ResponseWriter, r *http.Request) {
	n, err := h.st.CountAdmins()
	if err != nil {
		fail(w, r, err)
		return
	}
	if n > 0 {
		http.Redirect(w, r, "/admin/login", http.StatusFound)
		return
	}
	// The admin may have been removed while the server runs, after the code of
	// its start was used.
	h.setup.announce()
	h.render(w, r, "setup", map[string]any{"Title": "Setup", "Nav": false})
}

// AnnounceSetup writes the setup code to the log when no admin exists yet.
func (h *Handler) AnnounceSetup() error {
	n, err := h.st.CountAdmins()
	if err != nil {
		return err
	}
	if n == 0 {
		h.setup.announce()
	}
	return nil
}

func (h *Handler) setupSubmit(w http.ResponseWriter, r *http.Request) {
	// A failed count must not read as "no admin yet": that would let anyone
	// create an admin while the database is unreadable.
	n, err := h.st.CountAdmins()
	if err != nil {
		fail(w, r, err)
		return
	}
	if n > 0 {
		http.Error(w, "admin already exists", http.StatusForbidden)
		return
	}
	if !h.setup.matches(strings.TrimSpace(r.FormValue("setup_code"))) {
		setFlash(w, r, "err", "wrong setup code: copy it from the server log")
		http.Redirect(w, r, "/admin/setup", http.StatusFound)
		return
	}
	user := r.FormValue("username")
	if user == "" {
		setFlash(w, r, "err", "enter a username")
		http.Redirect(w, r, "/admin/setup", http.StatusFound)
		return
	}
	hash, err := newPasswordHash(r)
	if err != nil {
		flashFail(w, r, err)
		http.Redirect(w, r, "/admin/setup", http.StatusFound)
		return
	}
	id, err := h.st.CreateAdmin(user, hash, signEntry(r, "admin created", user))
	if errors.Is(err, store.ErrAdminExists) {
		logFailure(r, err)
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	h.setup.spend()
	h.startSession(w, r, store.AdminUser{ID: id, PasswordHash: hash}, "/admin")
}

// ---- login / logout --------------------------------------------------------- //

func (h *Handler) loginForm(w http.ResponseWriter, r *http.Request) {
	n, err := h.st.CountAdmins()
	if err != nil {
		fail(w, r, err)
		return
	}
	if n == 0 {
		http.Redirect(w, r, "/admin/setup", http.StatusFound)
		return
	}
	h.render(w, r, "login", map[string]any{"Title": "Sign in", "Nav": false})
}

// comparePassword checks a password against a bcrypt hash. Tests replace it to
// see the work a sign-in does.
var comparePassword = bcrypt.CompareHashAndPassword

// noAdminHash stands in for the hash of a username that does not exist. It is
// the hash of a discarded random password, with the cost newPasswordHash uses.
const noAdminHash = "$2y$10$uRe6BCBIRGnIzAXKzrXjweNaQBgCkK9RddxzNZdZtSMu43WZlG27S"

// loginSubmit signs an admin in. It checks the password against a hash even
// when the username does not exist, because a faster answer would tell which
// usernames do. A failed lookup says nothing about the password, so it comes
// before the attempt is counted.
func (h *Handler) loginSubmit(w http.ResponseWriter, r *http.Request) {
	u, err := h.st.GetAdminByUsername(r.FormValue("username"))
	unknown := errors.Is(err, sql.ErrNoRows)
	if err != nil && !unknown {
		fail(w, r, err)
		return
	}
	if h.guesses.refuse(w, r) {
		return
	}
	if unknown {
		u.PasswordHash = noAdminHash
	}
	err = comparePassword([]byte(u.PasswordHash), []byte(r.FormValue("password")))
	if unknown || errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		if err := h.st.RecordAudit(failedSignIn(r, u)); err != nil {
			fail(w, r, err)
			return
		}
		setFlash(w, r, "err", "invalid credentials")
		http.Redirect(w, r, "/admin/login", http.StatusFound)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	h.guesses.clear(r)
	h.startSession(w, r, u, "/admin", signEntry(r, "signed in", u.Username))
}

// endSession ends one session. It records the sign-out only of a session that
// was open, because anyone can post a session id of their own making.
func (h *Handler) endSession(r *http.Request, session string) error {
	id, ok := h.st.SessionAdminID(session)
	if !ok {
		return h.st.DeleteSession(session)
	}
	u, err := h.st.GetAdmin(id)
	if err != nil {
		return err
	}
	return h.st.DeleteSession(session, signEntry(r, "signed out", u.Username))
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	if c, err := r.Cookie(sessionCookie); err == nil {
		// The browser drops its cookie either way, but a session row that
		// survives stays valid for anyone holding the token, so say so.
		if err := h.endSession(r, c.Value); err != nil {
			fail(w, r, explain(err, "signed out in this browser, but the server session could not be ended"))
			return
		}
	}
	http.Redirect(w, r, "/admin/login", http.StatusFound)
}

// startSession creates a server-side session for u, sets the cookie and sends
// the browser to next. When u's password was changed after u was read, it
// starts none and sends the browser to the sign-in page. It records audit with
// the session.
func (h *Handler) startSession(w http.ResponseWriter, r *http.Request, u store.AdminUser, next string, audit ...store.AuditEntry) {
	id := newToken()
	err := h.st.CreateSession(id, u, time.Now().Add(sessionTTL), audit...)
	if errors.Is(err, store.ErrAdminChanged) {
		flashFail(w, r, adminChanged(err))
		http.Redirect(w, r, "/admin/login", http.StatusFound)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: id, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(sessionTTL), Secure: secureCookie(r),
	})
	http.Redirect(w, r, next, http.StatusFound)
}

// staticFS is the panel's embedded static directory. fs.Sub fails only on an
// invalid directory name, so a failure is a build defect and stops startup.
var staticFS = func() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(fmt.Sprintf("admin: embedded static dir: %v", err))
	}
	return sub
}()

// newToken returns a random 32-byte hex token (session id / API key).
func newToken() string {
	b := make([]byte, 32)
	// crypto/rand.Read never returns an error on supported platforms; one would
	// mean no secure randomness, and a guessable session or key must not ship.
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("admin: crypto/rand: %v", err))
	}
	return hex.EncodeToString(b)
}
