package xapi

import (
	"errors"
	"testing"
)

// TestCheckTopicID checks the ids x.com reads (a digit run within int64, the
// bound measured live) pass and the ones it answers with errors are refused as
// ErrBadInput.
func TestCheckTopicID(t *testing.T) {
	for _, id := range []string{"0", "12", "9223372036854775807"} {
		if err := CheckTopicID(id); err != nil {
			t.Errorf("CheckTopicID(%q) = %v; want nil", id, err)
		}
	}
	for _, id := range []string{"", "abc", "12a", "-12", "+12", " 12", "9223372036854775808"} {
		if err := CheckTopicID(id); !errors.Is(err, ErrBadInput) {
			t.Errorf("CheckTopicID(%q) = %v; want ErrBadInput", id, err)
		}
	}
}

// TestParseTopic checks a known topic maps every field and the empty topic x.com
// sends for an unknown id gives nil.
func TestParseTopic(t *testing.T) {
	got := parseTopic(map[string]any{"description": "All about examples", "following": true,
		"icon_url": "https://example.com/topic.png", "id": "VG9waWM6MTI=", "name": "Example",
		"not_interested": true, "topic_id": "12"})
	want := Topic{ID: "12", Name: "Example", Description: "All about examples",
		IconURL: "https://example.com/topic.png", Following: true, NotInterested: true}
	if got == nil || *got != want {
		t.Errorf("parseTopic = %+v; want %+v", got, want)
	}
	if got := parseTopic(map[string]any{"id": "VG9waWM6MQ==", "name": "", "topic_id": ""}); got != nil {
		t.Errorf("unknown topic: parseTopic = %+v; want nil", got)
	}
}
