package server

import (
	"encoding/csv"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestCSVCellsRunNoFormula checks no text cell starts with a character that
// makes a spreadsheet read it as a formula. The characters are the ones OWASP
// lists under CSV Injection. Anyone on x.com chooses the text of a tweet and
// the name of a profile, so a cell must open as text.
func TestCSVCellsRunNoFormula(t *testing.T) {
	type record struct {
		Text   string   `json:"text"`
		Count  int      `json:"count"`
		Nested []string `json:"nested"`
	}
	cases := []struct{ text, want string }{
		{`=HYPERLINK("https://example.com","x")`, `'=HYPERLINK("https://example.com","x")`},
		{"+1", "'+1"},
		{"-1", "'-1"},
		{"@SUM(1)", "'@SUM(1)"},
		{"\t=1", "'\t=1"},
		{"\r=1", "'\r=1"},
		{"\n=1", "'\n=1"},
		{"＝1", "'＝1"},
		{"＋1", "'＋1"},
		{"－1", "'－1"},
		{"＠SUM(1)", "'＠SUM(1)"},
		{"  =1", "'  =1"},
		{"  two spaces", "  two spaces"},
		{"1 + 1 = 2", "1 + 1 = 2"},
		{"'quoted'", "'quoted'"},
		{"", ""},
	}
	rows := make([]record, 0, len(cases))
	for _, c := range cases {
		rows = append(rows, record{Text: c.text, Count: -5, Nested: []string{"=1"}})
	}
	w := httptest.NewRecorder()
	if !writeCSV(w, rows) {
		t.Fatal("writeCSV refused a slice of structs")
	}
	got, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatalf("read the CSV back: %v", err)
	}
	if len(got) != len(cases)+1 || !slices.Equal(got[0], []string{"text", "count", "nested"}) {
		t.Fatalf("%d rows with header %q, want %d with the json names", len(got), got[0], len(cases)+1)
	}
	for i, c := range cases {
		if want := []string{c.want, "-5", `["=1"]`}; !slices.Equal(got[i+1], want) {
			t.Errorf("text %q: row %q, want %q", c.text, got[i+1], want)
		}
	}
}
