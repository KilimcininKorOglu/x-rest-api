package store

import (
	"path/filepath"
	"testing"
)

// TestRateLimitReserve checks the reserve reads as 10 when unset, as stored
// for 0 to 99, and fails for anything else: 100 or more would lock an account
// on every reply, and a silent default would hide a corrupt value.
func TestRateLimitReserve(t *testing.T) {
	cases := []struct {
		stored  string
		want    int
		wantErr bool
	}{
		{"", 10, false},
		{"0", 0, false},
		{"25", 25, false},
		{"99", 99, false},
		{"100", 0, true},
		{"-1", 0, true},
		{"abc", 0, true},
		{"1.5", 0, true},
	}
	for _, c := range cases {
		t.Run(c.stored, func(t *testing.T) {
			s, err := Open(filepath.Join(t.TempDir(), "reserve.db"))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() {
				if err := s.Close(); err != nil {
					t.Errorf("close: %v", err)
				}
			})
			if c.stored != "" {
				if err := s.SetSetting(SettingRateLimitReserve, c.stored); err != nil {
					t.Fatalf("SetSetting: %v", err)
				}
			}
			got, err := s.RateLimitReserve()
			if (err != nil) != c.wantErr || got != c.want {
				t.Errorf("RateLimitReserve = %d, %v; want %d, error %v", got, err, c.want, c.wantErr)
			}
		})
	}
}
