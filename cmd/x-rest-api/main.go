// Command x-rest-api serves x.com's private GraphQL surfaces as a REST API and an
// htmx admin panel on one port. Only PORT (and optionally DB_PATH) come from the
// environment; every other setting lives in SQLite and is managed from /admin.
// The backup and restore commands copy that database out and back in.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"x-rest-api/internal/config"
	"x-rest-api/internal/server"
	"x-rest-api/internal/server/admin"
	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

func main() {
	if err := command(os.Args[1:], os.Stdout); err != nil {
		log.Fatalf("x-rest-api: %v", err)
	}
}

// joinClose closes c and joins a close error into *err, so a failed database
// close at shutdown reaches main's exit status instead of being dropped.
func joinClose(c io.Closer, err *error) {
	*err = errors.Join(*err, c.Close())
}

func run() (err error) {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer joinClose(st, &err)

	sess, err := newSession(st)
	if err != nil {
		return err
	}
	sess.SetHomeAccount(homeAccount(st))
	if err := applyStoredQueryIDs(st, sess); err != nil {
		return err
	}

	srv := server.NewServer(st, sess)
	srv.SetRefresh(refreshQueryIDs(st, sess)) // auto-refresh queryIds when x.com reports code 336
	// The admin panel is built after the server, because its account test runs
	// through the server's session and rotation pool.
	adminH := admin.New(st, srv.RefreshQueryIDs, srv.ProbeAccount, srv.VerifyCookies)
	adminH.OnAccountDeleted(sess.ForgetAccount)
	if err := adminH.AnnounceSetup(); err != nil {
		return err
	}
	handler, err := srv.Routes(adminH.Router())
	if err != nil {
		return err
	}
	httpSrv := newHTTPServer(cfg.Addr, handler, clientTimeouts)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go retentionLoop(ctx, st)
	go backupLoop(ctx, st, cfg.DBPath)
	go srv.RunQueryIDRefreshLoop(ctx)

	go func() {
		log.Printf("x-rest-api listening on %s (admin: /admin, api: /v1)", cfg.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	cancel()
	log.Println("x-rest-api shutting down")
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutCancel()
	return httpSrv.Shutdown(shutCtx)
}

// manifestSession is the part of xapi.Session a refresh uses: it reads x.com's
// web client and takes the result.
type manifestSession interface {
	FetchManifest() (map[string]string, map[string][]string, error)
	SetQueryIDs(map[string]string)
	SetFeatureSwitches(map[string][]string)
}

// refreshQueryIDs returns a closure that pulls live queryIds from the x.com
// bundle, persists them, and applies them to the running session. A mutex
// serialises the manual, hourly and request-triggered refreshes, which share
// the session's chunk cache.
func refreshQueryIDs(st *store.Store, sess manifestSession) func() (int, error) {
	var mu sync.Mutex
	return func() (int, error) {
		mu.Lock()
		defer mu.Unlock()
		ids, feats, err := sess.FetchManifest()
		if err != nil {
			return 0, err
		}
		if err := st.UpsertQueryIDs(ids); err != nil {
			return 0, err
		}
		merged, err := st.AllQueryIDs()
		if err != nil {
			return 0, err
		}
		sess.SetQueryIDs(merged)
		// Feature-flag names are applied in-memory only; ops.json holds the base
		// values, and the next refresh repopulates the discovered flags.
		sess.SetFeatureSwitches(feats)
		return len(ids), nil
	}
}

// newSession builds the shared upstream transport from the stored settings. A
// setting that cannot be read is an error: starting with a silent default would
// drop the operator's proxy or TLS profile without a trace.
func newSession(st *store.Store) (*xapi.Session, error) {
	keys := []string{store.SettingUserAgent, store.SettingProxy, store.SettingTxID, store.SettingClientProfile}
	vals := make([]string, len(keys))
	for i, k := range keys {
		v, err := st.GetSetting(k, "")
		if err != nil {
			return nil, fmt.Errorf("read setting %s: %w", k, err)
		}
		vals[i] = v
	}
	return xapi.NewSession(vals[0], vals[1], vals[2], vals[3])
}

// applyStoredQueryIDs loads the persisted queryId overrides into the session,
// so a restart keeps the last refresh. A read failure is returned rather than
// starting on the embedded queryIds without notice.
func applyStoredQueryIDs(st *store.Store, sess *xapi.Session) error {
	ids, err := st.AllQueryIDs()
	if err != nil {
		return fmt.Errorf("load query ids: %w", err)
	}
	if len(ids) > 0 {
		sess.SetQueryIDs(ids)
	}
	return nil
}

// homeAccount returns the source of the account whose cookies load x.com/home:
// the first enabled account, read at each load so a newly added account is used.
func homeAccount(st *store.Store) func() (xapi.Account, error) {
	return func() (xapi.Account, error) {
		a, err := st.FirstEnabledAccount()
		if errors.Is(err, sql.ErrNoRows) {
			return xapi.Account{}, errors.New("no enabled account")
		}
		if err != nil {
			return xapi.Account{}, err
		}
		return xapi.Account{ID: a.ID, Label: a.Label, AuthToken: a.AuthToken, CT0: a.CT0, Proxy: a.Proxy}, nil
	}
}

// retentionLoop periodically prunes old request logs per the retention setting.
func retentionLoop(ctx context.Context, st *store.Store) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := st.DeleteLogsOlderThan(st.GetSettingInt(store.SettingLogRetention, 0)); err != nil {
				log.Printf("retention: %v", err)
			}
			if err := st.PurgeExpiredAccountLocks(); err != nil {
				log.Printf("retention: purge locks: %v", err)
			}
		}
	}
}
