package xapi

import (
	"reflect"
	"strings"
	"testing"
)

// TestPathRowsReadsDigitRuns checks the reference transform of the animation
// path: split at "C", turn every non-digit run into a separator, read each
// digit run as an int, and keep an empty segment as a nil row so row indices
// keep their position.
func TestPathRowsReadsDigitRuns(t *testing.T) {
	rows, err := pathRows("M 10 20 C 30.5 -40 C")
	if err != nil {
		t.Fatalf("pathRows: %v", err)
	}
	want := [][]int{{10, 20}, {30, 5, 40}, nil}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %v, want %v", rows, want)
	}
}

// TestPathRowsRefusesOverflow checks a digit run too large for an int fails
// instead of reading as 0, which would build a wrong animation key.
func TestPathRowsRefusesOverflow(t *testing.T) {
	rows, err := pathRows("1 2 C 3 99999999999999999999 C 4")
	if err == nil {
		t.Fatalf("rows = %v, want an error for an int overflow", rows)
	}
	if rows != nil || !strings.Contains(err.Error(), "animation path number") {
		t.Errorf("rows = %v, err = %v; want nil rows and a named error", rows, err)
	}
}
