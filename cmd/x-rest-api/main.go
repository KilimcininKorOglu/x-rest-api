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
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"x-rest-api/internal/config"
	"x-rest-api/internal/logging"
	"x-rest-api/internal/server"
	"x-rest-api/internal/server/admin"
	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

func main() {
	err := command(os.Args[1:], os.Stdout)
	switch {
	case err == nil:
		return
	case len(os.Args) == 1: // the server, whose errors belong in its log
		logging.Errorf(context.Background(), "x-rest-api: %v", err)
	default:
		fmt.Fprintln(os.Stderr, "x-rest-api:", err)
	}
	os.Exit(1)
}

// joinClose closes c and joins a close error into *err, so a failed database
// close at shutdown reaches main's exit status instead of being dropped.
func joinClose(c io.Closer, err *error) {
	*err = errors.Join(*err, c.Close())
}

func run() (err error) {
	logging.Setup(os.Stdout)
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
	if err := applyStoredManifest(st, sess); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv := server.NewServer(st, sess)
	srv.SetRefresh(refreshQueryIDs(ctx, st, sess)) // auto-refresh queryIds when x.com reports code 336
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
	l, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	logging.Infof(ctx, "x-rest-api listening on %s (admin: /admin, api: /v1)", cfg.Addr)
	return serve(ctx, stop, l, newHTTPServer(cfg.Addr, handler, clientTimeouts), stopTimes,
		func() { retentionLoop(ctx, st) },
		func() { backupLoop(ctx, st, cfg.DBPath) },
		func() { srv.RunQueryIDRefreshLoop(ctx) })
}

// manifestSession is the part of xapi.Session a refresh uses: it reads x.com's
// web client and takes the result.
type manifestSession interface {
	FetchManifest(context.Context) (map[string]string, map[string][]string, error)
	SetQueryIDs(map[string]string)
	SetFeatureSwitches(map[string][]string)
}

// refreshQueryIDs returns a closure that pulls live queryIds and feature flags
// from the x.com bundle, persists them, and applies them to the running session. A mutex
// serialises the manual, hourly and request-triggered refreshes, which share
// the session's chunk cache. Every refresh ends with ctx.
func refreshQueryIDs(ctx context.Context, st *store.Store, sess manifestSession) func() (int, error) {
	var mu sync.Mutex
	return func() (int, error) {
		mu.Lock()
		defer mu.Unlock()
		ids, feats, err := sess.FetchManifest(ctx)
		if err != nil {
			return 0, err
		}
		if err := st.SaveManifest(ids, feats); err != nil {
			return 0, fmt.Errorf("%w: save query ids: %w", store.ErrStorage, err)
		}
		if err := applyStoredManifest(st, sess); err != nil {
			return 0, fmt.Errorf("%w: %w", store.ErrStorage, err)
		}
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

// applyStoredManifest loads the persisted queryIds and feature flags into the
// session, at startup and after a refresh, so a restart keeps the last refresh.
// A read failure is returned rather than starting on the embedded queryIds
// without notice.
func applyStoredManifest(st *store.Store, sess manifestSession) error {
	ids, err := st.AllQueryIDs()
	if err != nil {
		return fmt.Errorf("load query ids: %w", err)
	}
	flags, err := st.AllFeatureFlags()
	if err != nil {
		return fmt.Errorf("load feature flags: %w", err)
	}
	sess.SetQueryIDs(ids)
	sess.SetFeatureSwitches(flags)
	return nil
}

// homeAccount returns the source of the account whose cookies load x.com/home:
// the first enabled account, read at each load so a newly added account is used.
// The error becomes part of a page-load error the panel shows, so a database
// failure is logged here and named without its text.
func homeAccount(st *store.Store) func() (xapi.Account, error) {
	return func() (xapi.Account, error) {
		a, err := st.FirstEnabledAccount()
		if errors.Is(err, sql.ErrNoRows) {
			return xapi.Account{}, errors.New("no enabled account")
		}
		if err != nil {
			logging.Errorf(context.Background(), "home account: %v", err)
			return xapi.Account{}, store.ErrStorage
		}
		return xapi.Account{ID: a.ID, Label: a.Label, AuthToken: a.AuthToken, CT0: a.CT0, Proxy: a.Proxy}, nil
	}
}

// pruneLogs deletes the request logs older than the retention setting. A setting
// that cannot be read deletes nothing and is an error: read as 0 it would keep
// the logs forever without a trace.
func pruneLogs(st *store.Store) error {
	days, err := st.LogRetention()
	if err != nil {
		return err
	}
	_, err = st.DeleteLogsOlderThan(days)
	return err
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
			if err := pruneLogs(st); err != nil {
				logging.Errorf(ctx, "retention: %v", err)
			}
			if err := st.PurgeExpiredAccountLocks(); err != nil {
				logging.Errorf(ctx, "retention: purge locks: %v", err)
			}
		}
	}
}
