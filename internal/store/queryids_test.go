package store

import (
	"reflect"
	"testing"
)

// TestQueryIDsAreSavedTogether checks a save that fails midway keeps none of its
// ids: a part of them would mix the queryIds of two x.com releases, and the next
// start would load the mix. The trigger refuses the second new row, whichever
// operation it is.
func TestQueryIDsAreSavedTogether(t *testing.T) {
	s := openTemp(t)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_midway BEFORE INSERT ON query_ids
		WHEN (SELECT COUNT(*) FROM query_ids) > 0
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := s.SaveManifest(map[string]string{"SearchTimeline": "new1", "UserTweets": "new2"}, nil); err == nil {
		t.Error("the save reported no error")
	}
	got, err := s.AllQueryIDs()
	if err != nil {
		t.Fatalf("AllQueryIDs: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("stored queryIds after the failed save = %v, want none", got)
	}
}

// TestAReleaseWithoutFlagsClearsThem checks an operation found again with a
// queryId but without flags loses the flags of the older release, while one the
// refresh did not find keeps its own.
func TestAReleaseWithoutFlagsClearsThem(t *testing.T) {
	s := openTemp(t)
	old := map[string][]string{"SearchTimeline": {"flag_a"}, "CallQuery": {"flag_c"}}
	if err := s.SaveManifest(map[string]string{"SearchTimeline": "old1", "CallQuery": "old2"}, old); err != nil {
		t.Fatalf("SaveManifest: %v", err)
	}
	if err := s.SaveManifest(map[string]string{"SearchTimeline": "new1"}, nil); err != nil {
		t.Fatalf("SaveManifest: %v", err)
	}
	got, err := s.AllFeatureFlags()
	if want := map[string][]string{"CallQuery": {"flag_c"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("flags = %v, %v; want %v", got, err, want)
	}
}

// TestFlagsAreSavedWithTheirQueryIDs checks a save whose feature flags fail
// keeps none of the queryIds either: they belong to one x.com release.
func TestFlagsAreSavedWithTheirQueryIDs(t *testing.T) {
	s := openTemp(t)
	execAll(t, s, `CREATE TRIGGER fail_flags BEFORE INSERT ON feature_flags
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	if err := s.SaveManifest(map[string]string{"SearchTimeline": "new1"}, map[string][]string{"SearchTimeline": {"flag_a"}}); err == nil {
		t.Error("the save reported no error")
	}
	ids, err := s.AllQueryIDs()
	if err != nil || len(ids) != 0 {
		t.Errorf("stored queryIds after the failed save = %v, %v; want none", ids, err)
	}
}
