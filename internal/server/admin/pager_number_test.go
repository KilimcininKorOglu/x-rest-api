package admin

import "testing"

// TestPagerNumberReadsQueryValues checks the pager's number parser: a valid
// value is kept, and a hostile one (letters, a float, an int overflow, empty)
// reads as 0, which the pager clamps to page 1 rather than the last page.
func TestPagerNumberReadsQueryValues(t *testing.T) {
	cases := map[string]int{"3": 3, "100": 100, "": 0, "abc": 0, "2.5": 0, "99999999999999999999": 0}
	for in, want := range cases {
		if got := atoi(in); got != want {
			t.Errorf("atoi(%q) = %d, want %d", in, got, want)
		}
	}
}
