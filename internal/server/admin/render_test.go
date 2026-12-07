package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"x-rest-api/internal/store"
)

// seededStore is signedInStore plus one row of everything a page lists: a lock
// on the account, an API key, a request log row and a query-id override. Pages
// render their row templates only when a row exists, so a template error inside
// a range loop shows only with data.
func seededStore(t *testing.T) *store.Store {
	t.Helper()
	st, accID := signedInStore(t)
	if err := st.LockAccountOp(accID, "SearchTimeline", time.Now().Add(10*time.Minute)); err != nil {
		t.Fatalf("LockAccountOp: %v", err)
	}
	if _, err := st.CreateAPIKey("reader", "k-0001", false, &accID); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	upstream := 429
	if err := st.InsertLog(store.RequestLog{
		TS: time.Now(), AccountID: &accID, Method: http.MethodGet, Path: "/v1/users/example_user",
		Status: 503, DurationMS: 12, UpstreamStatus: &upstream, Error: "rate limited", RemoteIP: "192.0.2.10",
	}); err != nil {
		t.Fatalf("InsertLog: %v", err)
	}
	if err := st.UpsertQueryIDs(map[string]string{"UserByScreenName": "q-0001"}); err != nil {
		t.Fatalf("UpsertQueryIDs: %v", err)
	}
	return st
}

// TestPagesRenderEveryPostFormWithSessionToken renders every signed-in page
// with data and checks each POST form carries this session's CSRF token. A
// form without it is refused by csrfGuard, so the button it holds would
// silently stop working.
func TestPagesRenderEveryPostFormWithSessionToken(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	tokenInput := `name="csrf" value="` + sessionCSRF(sessionA) + `"`
	for _, path := range []string{"/", "/accounts", "/keys", "/logs", "/query-ids", "/settings"} {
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
