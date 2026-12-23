package xapi

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// processingX is x.com's upload of a video: FINALIZE answers that processing is
// pending, and each STATUS gives the next state, the last one repeating. A
// state of "500" is a server error.
type processingX struct {
	tls_client.HttpClient
	states   []string
	statuses []string // the query of each STATUS request
}

func (p *processingX) Do(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet {
		return p.answerStatus(req), nil
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(body), "command=FINALIZE") {
		return uploadReply(http.StatusOK, "pending"), nil
	}
	return uploadReply(http.StatusOK, ""), nil
}

func (p *processingX) answerStatus(req *http.Request) *http.Response {
	p.statuses = append(p.statuses, req.URL.RawQuery)
	state := p.states[min(len(p.statuses), len(p.states))-1]
	if state == "500" {
		return uploadReply(http.StatusInternalServerError, "")
	}
	return uploadReply(http.StatusOK, state)
}

// uploadReply is an upload reply for media 5, with processing_info when state
// is set.
func uploadReply(status int, state string) *http.Response {
	body := `{"media_id_string":"5"}`
	if state != "" {
		body = fmt.Sprintf(`{"media_id_string":"5","processing_info":{"state":%q,"check_after_secs":1}}`, state)
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// uploadCase is one course of the processing: the states x.com reports, the id
// the upload returns ("" for an error) and how many STATUS requests it takes (0
// when only the end of the wait matters).
type uploadCase struct {
	name   string
	states []string
	id     string
	asked  int
}

// TestUploadWaitsForProcessing checks a video's id is returned only after x.com
// says the processing succeeded, because a tweet with the id is refused before.
// Processing that fails, a status that cannot be read and processing that never
// ends are errors without an id, and the wait has an end.
func TestUploadWaitsForProcessing(t *testing.T) {
	for _, c := range []uploadCase{
		{"succeeds later", []string{"pending", "in_progress", "succeeded"}, "5", 3},
		{"fails", []string{"in_progress", "failed"}, "", 2},
		{"status error", []string{"500"}, "", 1},
		{"never ends", []string{"in_progress"}, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkUpload(t, c) })
		})
	}
}

func checkUpload(t *testing.T, c uploadCase) {
	t.Helper()
	x := &processingX{states: c.states}
	client := NewClientFor(NewSessionWithClient(x, "pinned"), Account{AuthToken: "a", CT0: "b"})
	start := time.Now()
	id, err := client.UploadMedia(strings.NewReader("video"), 5, "video/mp4")
	if id != c.id || (err == nil) != (c.id != "") {
		t.Errorf("UploadMedia = %q, %v; want id %q", id, err, c.id)
	}
	if waited := time.Since(start); waited > 5*time.Minute {
		t.Errorf("waited %s, want an end within 5 minutes", waited)
	}
	if len(x.statuses) == 0 || (c.asked != 0 && len(x.statuses) != c.asked) {
		t.Fatalf("%d status requests, want %d", len(x.statuses), c.asked)
	}
	if got := x.statuses[0]; got != "command=STATUS&media_id=5" {
		t.Errorf("status query %q, want the state of media 5", got)
	}
}
