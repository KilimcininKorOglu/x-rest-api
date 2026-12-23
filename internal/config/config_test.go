package config

import "testing"

// TestLoadReadsPortAndDBPath checks the documented defaults, port 8430 on every
// interface and data/x-rest-api.db, and that each variable replaces only its own
// default. An empty variable counts as unset.
func TestLoadReadsPortAndDBPath(t *testing.T) {
	cases := []struct {
		name, port, dbPath string
		want               Config
	}{
		{"nothing set", "", "", Config{Addr: ":8430", DBPath: "data/x-rest-api.db"}},
		{"port only", "9000", "", Config{Addr: ":9000", DBPath: "data/x-rest-api.db"}},
		{"path only", "", "/srv/x.db", Config{Addr: ":8430", DBPath: "/srv/x.db"}},
		{"both", "9000", "/srv/x.db", Config{Addr: ":9000", DBPath: "/srv/x.db"}},
	}
	for _, c := range cases {
		t.Setenv("PORT", c.port)
		t.Setenv("DB_PATH", c.dbPath)
		if got := Load(); got != c.want {
			t.Errorf("%s: Load() = %+v, want %+v", c.name, got, c.want)
		}
	}
}
