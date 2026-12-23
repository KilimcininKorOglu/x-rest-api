package main

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"x-rest-api/internal/store"
)

// manifestFake answers a refresh with a fixed manifest and keeps what the
// refresh applied.
type manifestFake struct {
	ids     map[string]string
	feats   map[string][]string
	err     error
	applied map[string]string
	flags   map[string][]string
}

func (f *manifestFake) FetchManifest() (map[string]string, map[string][]string, error) {
	return f.ids, f.feats, f.err
}
func (f *manifestFake) SetQueryIDs(ids map[string]string)        { f.applied = ids }
func (f *manifestFake) SetFeatureSwitches(m map[string][]string) { f.flags = m }

// wantStoredIDs checks the queryIds the next start would load.
func wantStoredIDs(t *testing.T, st *store.Store, want map[string]string) {
	t.Helper()
	got, err := st.AllQueryIDs()
	if err != nil {
		t.Fatalf("AllQueryIDs: %v", err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("stored queryIds = %v, want %v", got, want)
	}
}

// TestRefreshSavesAndAppliesTheManifest checks a refresh reports how many ids
// x.com listed, keeps the stored id of an op x.com did not list, and gives the
// running session the same ids a restart would load.
func TestRefreshSavesAndAppliesTheManifest(t *testing.T) {
	st := openDB(t, filepath.Join(t.TempDir(), "t.db"))
	if err := st.UpsertQueryIDs(map[string]string{"SearchTimeline": "old1", "UserTweets": "old2"}); err != nil {
		t.Fatalf("UpsertQueryIDs: %v", err)
	}
	f := &manifestFake{
		ids:   map[string]string{"SearchTimeline": "new1"},
		feats: map[string][]string{"SearchTimeline": {"flag_a"}},
	}

	n, err := refreshQueryIDs(st, f)()

	if n != 1 || err != nil {
		t.Errorf("refresh = %d, %v; want 1 id", n, err)
	}
	want := map[string]string{"SearchTimeline": "new1", "UserTweets": "old2"}
	wantStoredIDs(t, st, want)
	if !maps.Equal(f.applied, want) {
		t.Errorf("session queryIds = %v, want %v", f.applied, want)
	}
	if !reflect.DeepEqual(f.flags, f.feats) {
		t.Errorf("session feature flags = %v, want %v", f.flags, f.feats)
	}
}

// TestFailedFetchChangesNothing checks a refresh that could not read x.com keeps
// the stored ids and leaves the session as it was.
func TestFailedFetchChangesNothing(t *testing.T) {
	st := openDB(t, filepath.Join(t.TempDir(), "t.db"))
	stored := map[string]string{"SearchTimeline": "old1"}
	if err := st.UpsertQueryIDs(stored); err != nil {
		t.Fatalf("UpsertQueryIDs: %v", err)
	}
	fetchErr := errors.New("x.com timed out")
	f := &manifestFake{ids: map[string]string{"SearchTimeline": "partial"}, err: fetchErr}

	if n, err := refreshQueryIDs(st, f)(); n != 0 || !errors.Is(err, fetchErr) {
		t.Errorf("refresh = %d, %v; want 0 and the fetch error", n, err)
	}
	wantStoredIDs(t, st, stored)
	if f.applied != nil || f.flags != nil {
		t.Errorf("a failed refresh applied ids %v and flags %v", f.applied, f.flags)
	}
}

// TestRefreshReportsABrokenStore checks a refresh whose ids cannot be written,
// or read back, is an error and does not reach the session: the session would
// then run on ids the next start does not have.
func TestRefreshReportsABrokenStore(t *testing.T) {
	for name, ids := range map[string]map[string]string{
		"write fails": {"SearchTimeline": "new1"},
		"read fails":  {}, // nothing to write, so the read is the first query
	} {
		f := &manifestFake{ids: ids}
		if n, err := refreshQueryIDs(closedStore(t), f)(); n != 0 || err == nil {
			t.Errorf("%s: refresh = %d, %v; want 0 and an error", name, n, err)
		}
		if f.applied != nil {
			t.Errorf("%s: the session got %v", name, f.applied)
		}
	}
}

// overlapFake reports a FetchManifest that starts while another one runs.
type overlapFake struct {
	manifestFake
	running atomic.Int32
	overlap atomic.Bool
}

func (f *overlapFake) FetchManifest() (map[string]string, map[string][]string, error) {
	if f.running.Add(1) > 1 {
		f.overlap.Store(true)
	}
	time.Sleep(10 * time.Millisecond)
	f.running.Add(-1)
	return map[string]string{"SearchTimeline": "new1"}, nil, nil
}

// TestRefreshesNeverOverlap checks the manual, hourly and request-triggered
// refreshes, which share one closure, run one after the other.
func TestRefreshesNeverOverlap(t *testing.T) {
	f := &overlapFake{}
	refresh := refreshQueryIDs(openDB(t, filepath.Join(t.TempDir(), "t.db")), f)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := refresh(); err != nil {
				t.Errorf("refresh: %v", err)
			}
		})
	}
	wg.Wait()
	if f.overlap.Load() {
		t.Error("two refreshes ran at the same time")
	}
}
