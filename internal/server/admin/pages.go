package admin

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

const logsPageSize = 50

// logPageSizes are the page sizes the logs view offers.
var logPageSizes = []int{25, 50, 100, 200}

// fail answers a page whose data could not be read. A page built from a failed
// read would show empty tables that look like "no accounts" or "no keys", so the
// error is shown instead.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	logFailure(r, err)
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// labelMaps returns id->label for accounts and id->name for keys, for log views.
func (h *Handler) labelMaps() (map[int64]string, map[int64]string, error) {
	accs, err := h.st.ListAccounts()
	if err != nil {
		return nil, nil, err
	}
	keys, err := h.st.ListAPIKeys()
	if err != nil {
		return nil, nil, err
	}
	accLabels := make(map[int64]string, len(accs))
	for _, a := range accs {
		accLabels[a.ID] = a.Label
	}
	keyNames := make(map[int64]string, len(keys))
	for _, k := range keys {
		keyNames[k.ID] = k.Name
	}
	return accLabels, keyNames, nil
}

// ---- dashboard -------------------------------------------------------------- //

func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	data, err := h.dashboardData()
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "dashboard", data)
}

func (h *Handler) dashboardData() (map[string]any, error) {
	data, err := h.poolData(time.Now())
	if err != nil {
		return nil, err
	}
	recent, err := h.st.ListLogs(store.LogFilter{Limit: 10})
	if err != nil {
		return nil, err
	}
	accLabels, _, err := h.labelMaps()
	if err != nil {
		return nil, err
	}
	data["Title"], data["Active"] = "Rotation map", "dashboard"
	data["Recent"], data["AccountLabels"] = recent, accLabels
	return data, nil
}

// railmapPartial serves the rotation map and its summary alone, for the
// dashboard's 30-second htmx refresh.
func (h *Handler) railmapPartial(w http.ResponseWriter, r *http.Request) {
	data, err := h.poolData(time.Now())
	if err != nil {
		fail(w, r, err)
		return
	}
	h.renderPartial(w, r, "dashboard", "pool", data)
}

// poolData reads what the rotation map and its summary strip show at now.
func (h *Handler) poolData(now time.Time) (map[string]any, error) {
	accs, locks, limit, err := h.poolState()
	if err != nil {
		return nil, err
	}
	fails, err := h.st.CountFailedSince(now.Add(-24 * time.Hour))
	if err != nil {
		return nil, err
	}
	return map[string]any{"Map": buildRailMap(accs, locks, limit, now), "Fails24h": fails}, nil
}

// poolState reads the accounts, their active locks and the daily cap: the
// inputs rotation itself decides from.
func (h *Handler) poolState() ([]store.Account, map[int64][]store.AccountLock, int, error) {
	accs, err := h.st.ListAccounts()
	if err != nil {
		return nil, nil, 0, err
	}
	locks, err := h.st.ActiveLocksByAccount()
	if err != nil {
		return nil, nil, 0, err
	}
	limit, err := h.st.SettingInt(store.SettingDailyRequestLimit)
	if err != nil {
		return nil, nil, 0, err
	}
	return accs, locks, limit, nil
}

// ---- accounts --------------------------------------------------------------- //

// accountRow is one Accounts table row: the account, its state for every
// operation, and the operations it is locked on.
type accountRow struct {
	store.Account
	State string
	Locks []LockView
	Via   string // the account's own proxy without credentials; empty: Settings proxy
}

// proxyVia shows an account's own proxy without its user name and password.
func proxyVia(proxy string) string {
	if proxy == "" {
		return ""
	}
	return xapi.ProxyDisplay(proxy)
}

func (h *Handler) accountsPage(w http.ResponseWriter, r *http.Request) {
	accs, locks, limit, err := h.poolState()
	if err != nil {
		fail(w, r, err)
		return
	}
	now := time.Now()
	scale := barScale(locks, now)
	rows := make([]accountRow, 0, len(accs))
	for _, a := range accs {
		rows = append(rows, accountRow{Account: a, State: baseState(a, limit, now), Locks: lockViews(locks[a.ID], now, scale), Via: proxyVia(a.Proxy)})
	}
	h.render(w, r, "accounts", map[string]any{
		"Title": "Accounts", "Active": "accounts", "Accounts": rows,
	})
}

// accountCreate stores an account under the handle its cookies belong to. The
// operator never types a label: x.com is asked who the cookies are, so the label
// always names the real account.
func (h *Handler) accountCreate(w http.ResponseWriter, r *http.Request) {
	at := strings.TrimSpace(r.FormValue("auth_token"))
	ct0 := strings.TrimSpace(r.FormValue("ct0"))
	proxy := strings.TrimSpace(r.FormValue("proxy"))
	handle, err := h.resolveHandle(at, ct0, proxy)
	if err == nil {
		_, err = h.st.CreateAccountVia(handle, at, ct0, proxy, r.FormValue("enabled") != "")
	}
	flashErr(w, r, err, "account @"+handle+" added")
	http.Redirect(w, r, "/admin/accounts", http.StatusFound)
}

// resolveHandle asks x.com, through the account's proxy, which account a
// cookie pair belongs to. A proxy the client cannot dial is refused first, so
// the cookies never leave through another address.
func (h *Handler) resolveHandle(authToken, ct0, proxy string) (string, error) {
	if authToken == "" || ct0 == "" {
		return "", errors.New("auth_token and ct0 are required")
	}
	if err := xapi.ValidateProxy(proxy); err != nil {
		return "", err
	}
	if h.verify == nil {
		return "", errors.New("the cookie check is not available, so the handle cannot be read")
	}
	return h.verify(authToken, ct0, proxy)
}

// accountProxy sets the proxy one account sends through. An empty value goes
// back to the Settings proxy. The next request of the account uses it.
func (h *Handler) accountProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/accounts")
	if !ok {
		return
	}
	proxy := strings.TrimSpace(r.FormValue("proxy"))
	err := xapi.ValidateProxy(proxy)
	if err == nil {
		err = h.st.SetAccountProxy(id, proxy)
	}
	msg := "account now uses the Settings proxy"
	if proxy != "" {
		msg = "account now uses " + xapi.ProxyDisplay(proxy)
	}
	flashErr(w, r, err, msg)
	http.Redirect(w, r, "/admin/accounts", http.StatusFound)
}

func (h *Handler) accountToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/accounts")
	if !ok {
		return
	}
	a, err := h.st.GetAccount(id)
	if err == nil {
		err = h.st.UpdateAccount(a.ID, a.Label, a.AuthToken, a.CT0, !a.Enabled)
	}
	flashErr(w, r, err, "account updated")
	http.Redirect(w, r, "/admin/accounts", http.StatusFound)
}

// accountTest runs the on-demand cookie check and reports what it found. A real
// auth failure disables the account, so the flash says so explicitly.
func (h *Handler) accountTest(w http.ResponseWriter, r *http.Request) {
	if h.probe == nil {
		setFlash(w, r, "err", "the account test is not available")
		http.Redirect(w, r, "/admin/accounts", http.StatusFound)
		return
	}
	id, ok := idParam(w, r, "/admin/accounts")
	if !ok {
		return
	}
	handle, disabled, err := h.probe(id)
	switch {
	case err != nil && disabled:
		flashFail(w, r, fmt.Errorf("account disabled: %w", err))
	case err != nil:
		flashFail(w, r, fmt.Errorf("test failed, the account was not changed: %w", err))
	default:
		setFlash(w, r, "ok", h.syncLabel(r, id, handle))
	}
	http.Redirect(w, r, "/admin/accounts", http.StatusFound)
}

// syncLabel stores the handle the probe reported and returns the flash message.
// The label tracks the handle, so an account renamed on x.com is picked up here.
func (h *Handler) syncLabel(r *http.Request, id int64, handle string) string {
	msg := "cookies valid, signed in as @" + handle
	if err := h.st.SetAccountLabel(id, handle); err != nil {
		logFailure(r, err)
		return msg + " (label unchanged: " + err.Error() + ")"
	}
	return msg
}

func (h *Handler) accountDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/accounts")
	if !ok {
		return
	}
	err := h.st.DeleteAccount(id)
	if err == nil {
		h.accountDeleted(id)
	}
	flashErr(w, r, err, "account deleted")
	http.Redirect(w, r, "/admin/accounts", http.StatusFound)
}

// ---- API keys --------------------------------------------------------------- //

func (h *Handler) keysPage(w http.ResponseWriter, r *http.Request) {
	keys, err := h.st.ListAPIKeys()
	if err != nil {
		fail(w, r, err)
		return
	}
	accs, err := h.st.ListAccounts()
	if err != nil {
		fail(w, r, err)
		return
	}
	accLabels := make(map[int64]string, len(accs))
	for _, a := range accs {
		accLabels[a.ID] = a.Label
	}
	data := map[string]any{
		"Title": "API keys", "Active": "keys",
		"Keys": keys, "Accounts": accs, "AccountLabels": accLabels,
	}
	if c, err := r.Cookie("newkey"); err == nil && c.Value != "" {
		data["NewKey"] = c.Value
		// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
		http.SetCookie(w, &http.Cookie{Name: "newkey", Value: "", Path: "/admin", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	}
	h.render(w, r, "keys", data)
}

func (h *Handler) keyCreate(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	if name == "" {
		setFlash(w, r, "err", "name is required")
		http.Redirect(w, r, "/admin/keys", http.StatusFound)
		return
	}
	bound, err := boundAccount(r)
	if err != nil {
		flashFail(w, r, err)
		http.Redirect(w, r, "/admin/keys", http.StatusFound)
		return
	}
	key := newToken()
	if _, err := h.st.CreateAPIKey(name, key, r.FormValue("can_write") != "", bound); err != nil {
		flashFail(w, r, err)
		http.Redirect(w, r, "/admin/keys", http.StatusFound)
		return
	}
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{Name: "newkey", Value: key, Path: "/admin", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	http.Redirect(w, r, "/admin/keys", http.StatusFound)
}

func (h *Handler) keyToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/keys")
	if !ok {
		return
	}
	flashErr(w, r, h.toggleKey(id), "key updated")
	http.Redirect(w, r, "/admin/keys", http.StatusFound)
}

// toggleKey flips one key's enabled flag. A key that does not exist is an
// error, so the operator never sees "key updated" for a change that did not
// happen.
func (h *Handler) toggleKey(id int64) error {
	keys, err := h.st.ListAPIKeys()
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.ID == id {
			return h.st.UpdateAPIKey(k.ID, k.Name, !k.Enabled, k.CanWrite, k.BoundAccountID)
		}
	}
	return fmt.Errorf("no API key with id %d", id)
}

func (h *Handler) keyDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/keys")
	if !ok {
		return
	}
	flashErr(w, r, h.st.DeleteAPIKey(id), "key deleted")
	http.Redirect(w, r, "/admin/keys", http.StatusFound)
}

// ---- feeds ------------------------------------------------------------------ //

// feedsPage lists every saved RSS feed. The store keeps only the hash of a
// feed's address, so the page cannot show the address.
func (h *Handler) feedsPage(w http.ResponseWriter, r *http.Request) {
	feeds, err := h.st.ListFeeds()
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "feeds", map[string]any{"Title": "Feeds", "Active": "feeds", "Feeds": feeds})
}

func (h *Handler) feedDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "/admin/feeds")
	if !ok {
		return
	}
	flashErr(w, r, h.st.DeleteFeed(id), "feed deleted")
	http.Redirect(w, r, "/admin/feeds", http.StatusFound)
}

// ---- logs ------------------------------------------------------------------- //

func (h *Handler) logsPage(w http.ResponseWriter, r *http.Request) {
	data, err := h.logData(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "logs", data)
}

func (h *Handler) logsTable(w http.ResponseWriter, r *http.Request) {
	data, err := h.logData(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	h.renderPartial(w, r, "logs", "logstable", data)
}

func (h *Handler) logData(r *http.Request) (map[string]any, error) {
	q := r.URL.Query()
	path := q.Get("path")
	size := logPageSize(q.Get("size"))
	total, err := h.st.CountLogsFiltered(store.LogFilter{Path: path})
	if err != nil {
		return nil, err
	}
	last := max(1, (total+size-1)/size)
	page := min(max(1, atoi(q.Get("page"))), last)
	offset := (page - 1) * size
	logs, err := h.st.ListLogs(store.LogFilter{Path: path, Limit: size, Offset: offset})
	if err != nil {
		return nil, err
	}
	accLabels, keyNames, err := h.labelMaps()
	if err != nil {
		return nil, err
	}
	from := 0
	if total > 0 {
		from = offset + 1
	}
	return map[string]any{
		"Title": "Request log", "Active": "logs",
		"Logs":          logs,
		"Filter":        map[string]any{"Path": path, "Size": size, "Page": page},
		"AccountLabels": accLabels,
		"KeyNames":      keyNames,
		"Total":         total,
		"Page":          page,
		"LastPage":      last,
		"PageSizes":     logPageSizes,
		"Pages":         pageNumbers(page, last),
		"From":          from,
		"To":            offset + len(logs),
	}, nil
}

// logPageSize clamps a requested page size to the sizes the view offers, so a
// hand-edited query string cannot ask for an unbounded page.
func logPageSize(s string) int {
	if n := atoi(s); slices.Contains(logPageSizes, n) {
		return n
	}
	return logsPageSize
}

// pageNumbers returns the page numbers the pager shows, with 0 standing for a
// gap. It keeps the first page, the last page and the pages around the current
// one, so the pager stays short on a long log.
func pageNumbers(cur, last int) []int {
	var out []int
	for p := 1; p <= last; p++ {
		if p == 1 || p == last || (p >= cur-2 && p <= cur+2) {
			out = append(out, p)
			continue
		}
		if n := len(out); n > 0 && out[n-1] != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// ---- query IDs -------------------------------------------------------------- //

func (h *Handler) queryIDsPage(w http.ResponseWriter, r *http.Request) {
	ids, err := h.st.ListQueryIDs()
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "query-ids", map[string]any{
		"Title": "Query IDs", "Active": "queryids", "QueryIDs": ids,
		"AutoRefresh": h.st.GetSettingBool(store.SettingAutoRefreshQueryIDs, false),
	})
}

func (h *Handler) queryIDsRefresh(w http.ResponseWriter, r *http.Request) {
	if h.refresh == nil {
		setFlash(w, r, "err", "query-id refresh is not available")
		http.Redirect(w, r, "/admin/query-ids", http.StatusFound)
		return
	}
	n, err := h.refresh()
	if err != nil {
		flashFail(w, r, err)
	} else {
		setFlash(w, r, "ok", "refreshed "+strconv.Itoa(n)+" query IDs from x.com")
	}
	http.Redirect(w, r, "/admin/query-ids", http.StatusFound)
}

// ---- settings --------------------------------------------------------------- //

func (h *Handler) settingsPage(w http.ResponseWriter, r *http.Request) {
	data, err := h.settingsData()
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "settings", data)
}

// settingsData reads every setting the form shows. A read error stops the page:
// a form filled from defaults would save those defaults over the stored values.
func (h *Handler) settingsData() (map[string]any, error) {
	v := map[string]string{}
	for _, key := range []string{
		store.SettingEnableWrites, store.SettingPublicFallback, store.SettingEnableSearchFeeds,
		store.SettingAutoRefreshQueryIDs, store.SettingLogRetention, store.SettingDailyRequestLimit,
		store.SettingRateLimitReserve, store.SettingProxy, store.SettingUserAgent, store.SettingClientProfile,
		store.SettingTxID, store.SettingBackupKeep,
	} {
		s, err := h.st.GetSetting(key, "")
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", key, err)
		}
		v[key] = s
	}
	return map[string]any{
		"Title": "Settings", "Active": "settings",
		"EnableWrites":        truthy(v[store.SettingEnableWrites]),
		"PublicFallback":      truthy(v[store.SettingPublicFallback]),
		"SearchFeeds":         truthy(v[store.SettingEnableSearchFeeds]),
		"AutoRefreshQueryIDs": truthy(v[store.SettingAutoRefreshQueryIDs]),
		"LogRetention":        orZero(v[store.SettingLogRetention]),
		"DailyLimit":          orZero(v[store.SettingDailyRequestLimit]),
		"Reserve":             orDefault(v[store.SettingRateLimitReserve], strconv.Itoa(store.DefaultRateLimitReserve)),
		"BackupKeep":          orDefault(v[store.SettingBackupKeep], strconv.Itoa(store.DefaultBackupKeep)),
		"Proxy":               v[store.SettingProxy],
		"UserAgent":           v[store.SettingUserAgent],
		"ClientProfile":       v[store.SettingClientProfile],
		"TxID":                v[store.SettingTxID],
	}, nil
}

// truthy reads a stored boolean setting the way store.GetSettingBool does.
func truthy(s string) bool { return s == "true" || s == "1" }

// orZero shows an unset numeric setting as 0, the value it means.
func orZero(s string) string { return orDefault(s, "0") }

// orDefault shows an unset setting as def, the value it means.
func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (h *Handler) settingsSave(w http.ResponseWriter, r *http.Request) {
	if err := h.saveSettings(r); err != nil {
		flashFail(w, r, err)
	} else {
		setFlash(w, r, "ok", "settings saved (transport changes apply on restart)")
	}
	http.Redirect(w, r, "/admin/settings", http.StatusFound)
}

// saveSettings writes the submitted settings in form order and stops at the
// first store error, naming the setting that failed; the ones before it are
// already saved.
func (h *Handler) saveSettings(r *http.Request) error {
	pairs, err := settingsForm(r)
	if err != nil {
		return err
	}
	for _, kv := range pairs {
		if err := h.st.SetSetting(kv[0], kv[1]); err != nil {
			return fmt.Errorf("saving %s failed: %w", kv[0], err)
		}
	}
	return nil
}

// settingsForm maps the settings form to store key/value pairs. It checks every
// value before any is written, so a bad number saves nothing.
func settingsForm(r *http.Request) ([][2]string, error) {
	retention, err := wholeNumber(r, "log_retention_days")
	if err != nil {
		return nil, err
	}
	daily, err := wholeNumber(r, "daily_request_limit")
	if err != nil {
		return nil, err
	}
	reserve, err := reservePercent(r)
	if err != nil {
		return nil, err
	}
	backups, err := backupKeep(r)
	if err != nil {
		return nil, err
	}
	proxy := strings.TrimSpace(r.FormValue("proxy"))
	if err := xapi.ValidateProxy(proxy); err != nil {
		return nil, err
	}
	profile := strings.TrimSpace(r.FormValue("client_profile"))
	if err := xapi.ValidateProfile(profile); err != nil {
		return nil, err
	}
	return [][2]string{
		{store.SettingEnableWrites, checkbox(r, "enable_writes")},
		{store.SettingPublicFallback, checkbox(r, "enable_public_fallback")},
		{store.SettingEnableSearchFeeds, checkbox(r, "enable_search_feeds")},
		{store.SettingAutoRefreshQueryIDs, checkbox(r, "auto_refresh_query_ids")},
		{store.SettingLogRetention, retention},
		{store.SettingDailyRequestLimit, daily},
		{store.SettingRateLimitReserve, reserve},
		{store.SettingBackupKeep, backups},
		{store.SettingProxy, proxy},
		{store.SettingUserAgent, r.FormValue("user_agent")},
		{store.SettingClientProfile, profile},
		{store.SettingTxID, r.FormValue("tx_id")},
	}, nil
}

// wholeNumber reads a form field that must be 0 or a positive integer. An empty
// field means 0. Anything else is refused: read as 0, "abc" would turn log
// retention into "keep forever" and the daily cap into "unlimited".
func wholeNumber(r *http.Request, name string) (string, error) {
	v := strings.TrimSpace(r.FormValue(name))
	if v == "" {
		return "0", nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return "", fmt.Errorf("%s must be a whole number of 0 or more, got %q", name, v)
	}
	return strconv.Itoa(n), nil
}

// reservePercent reads the rate-limit reserve field: a whole number from 0 to
// 99. At 100 or more every reply would lock the account, so it is refused.
func reservePercent(r *http.Request) (string, error) {
	v, err := wholeNumber(r, "rate_limit_reserve_pct")
	if err != nil {
		return "", err
	}
	if n, err := strconv.Atoi(v); err != nil || n > 99 {
		return "", fmt.Errorf("rate_limit_reserve_pct must be from 0 to 99, got %q", v)
	}
	return v, nil
}

// backupKeep reads the number of daily backups to keep. An empty field means
// the default: read as 0 it would turn the backups off.
func backupKeep(r *http.Request) (string, error) {
	if strings.TrimSpace(r.FormValue("backup_keep")) == "" {
		return strconv.Itoa(store.DefaultBackupKeep), nil
	}
	return wholeNumber(r, "backup_keep")
}

// checkbox returns "true" when the form field is present, else "false".
func checkbox(r *http.Request, name string) string {
	if r.FormValue(name) != "" {
		return "true"
	}
	return "false"
}

// ---- helpers ---------------------------------------------------------------- //

// idParam reads the {id} path segment. A value that is not a positive integer
// is refused with an error flash and a redirect to back, so no handler acts on
// id 0 and reports a change that did not happen.
func idParam(w http.ResponseWriter, r *http.Request, back string) (int64, bool) {
	raw := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		setFlash(w, r, "err", "invalid id "+strconv.Quote(raw))
		http.Redirect(w, r, back, http.StatusFound)
		return 0, false
	}
	return id, true
}

// boundAccount reads the optional account a new key is bound to. An empty
// field means none; a value that is not an id is refused, because reading it
// as "none" would create a key the operator believes is bound. An id with no
// account is refused by the store's foreign key.
func boundAccount(r *http.Request) (*int64, error) {
	v := r.FormValue("bound_account_id")
	if v == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("bound account must be an account id, got %q", v)
	}
	return &id, nil
}

// atoi reads a numeric query value for the log pager. An absent, non-numeric or
// out-of-range value is 0, which the callers clamp to page 1 or the default page
// size, so a hand-edited query string still shows the first page.
func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// logFailure logs an error the panel shows: the browser drops it after one page
// view. The path names the action and its target id; EscapedPath keeps a line
// break in the path out of the log.
func logFailure(r *http.Request, err error) {
	log.Printf("admin: %s %s: %v", r.Method, r.URL.EscapedPath(), err)
}

// flashFail logs err and shows it on the next page.
func flashFail(w http.ResponseWriter, r *http.Request, err error) {
	logFailure(r, err)
	setFlash(w, r, "err", err.Error())
}

func flashErr(w http.ResponseWriter, r *http.Request, err error, okMsg string) {
	if err != nil {
		flashFail(w, r, err)
		return
	}
	setFlash(w, r, "ok", okMsg)
}
