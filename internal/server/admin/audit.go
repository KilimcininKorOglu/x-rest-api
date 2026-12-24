package admin

import (
	"net"
	"net/http"

	"x-rest-api/internal/store"
)

const auditPageSize = 50

// adminNameKey is the context key of the signed-in admin's username, which
// requireAuth sets.
type adminNameKey struct{}

// entry describes one action of the signed-in admin for the audit log. Pass no
// password, cookie or API key, and a proxy only through proxyVia.
func entry(r *http.Request, action, target, oldValue, newValue string) store.AuditEntry {
	name, _ := r.Context().Value(adminNameKey{}).(string)
	return store.AuditEntry{
		Admin: name, RemoteIP: remoteIP(r), Action: action, Target: target, OldValue: oldValue, NewValue: newValue,
	}
}

// signEntry describes a setup, a sign-in or a sign-out of the admin name. These
// routes run outside requireAuth, so the request does not carry the name.
func signEntry(r *http.Request, action, name string) store.AuditEntry {
	e := entry(r, action, name, "", "")
	e.Admin = name
	return e
}

// failedSignIn describes a refused sign-in. It names the username only when it
// is the admin's, because people type their password into the wrong field.
func failedSignIn(r *http.Request, u store.AdminUser) store.AuditEntry {
	name := u.Username
	if name == "" {
		name = "unknown username"
	}
	return entry(r, store.ActionSignInFailed, name, "", "")
}

// remoteIP returns the address the request came from. It reads no
// X-Forwarded-For, because any client can write one.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// onOff names the state of an account or a key.
func onOff(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

// proxyText names the proxy an account sends through, without credentials.
func proxyText(proxy string) string {
	if proxy == "" {
		return "Settings proxy"
	}
	return proxyVia(proxy)
}

// settingChanges lists the settings that pairs changes.
func settingChanges(r *http.Request, stored map[string]string, pairs [][2]string) []store.AuditEntry {
	var out []store.AuditEntry
	for _, kv := range pairs {
		key, before, after := kv[0], stored[kv[0]], kv[1]
		if before == after {
			continue
		}
		if key == store.SettingProxy {
			before, after = proxyVia(before), proxyVia(after)
		}
		out = append(out, entry(r, "setting changed", key, before, after))
	}
	return out
}

// accountDeletion lists what deleting a changes: the account goes, and the
// enabled keys bound to it are turned off.
func (h *Handler) accountDeletion(r *http.Request, a store.Account) ([]store.AuditEntry, error) {
	keys, err := h.st.ListAPIKeys()
	if err != nil {
		return nil, err
	}
	out := []store.AuditEntry{entry(r, "account deleted", "@"+a.Label, "", "")}
	for _, k := range keys {
		if k.Enabled && k.BoundAccountID != nil && *k.BoundAccountID == a.ID {
			out = append(out, entry(r, "API key disabled", k.Name, onOff(true), onOff(false)))
		}
	}
	return out, nil
}

// auditPage lists the actions of the operator, newest first.
func (h *Handler) auditPage(w http.ResponseWriter, r *http.Request) {
	data, err := h.auditData(atoi(r.URL.Query().Get("page")))
	if err != nil {
		fail(w, r, err)
		return
	}
	h.render(w, r, "audit", data)
}

func (h *Handler) auditData(page int) (map[string]any, error) {
	total, err := h.st.CountAudit()
	if err != nil {
		return nil, err
	}
	last := max(1, (total+auditPageSize-1)/auditPageSize)
	page = min(max(1, page), last)
	rows, err := h.st.ListAudit(auditPageSize, (page-1)*auditPageSize)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"Title": "Audit log", "Active": "audit",
		"Rows": rows, "Total": total, "Page": page, "LastPage": last, "Pages": pageNumbers(page, last),
	}, nil
}
