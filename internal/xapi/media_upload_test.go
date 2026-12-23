package xapi

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// uploadX is x.com's chunked upload: it joins the segments it gets and notes
// how much of the media had been read when the first one arrived.
type uploadX struct {
	tls_client.HttpClient
	t         *testing.T
	media     *bytes.Reader
	total     string
	got       []byte
	segments  int
	readFirst int64
	finalized bool
}

func (u *uploadX) Do(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	kind, params, err := mime.ParseMediaType(req.Header["content-type"][0])
	if err != nil {
		return nil, err
	}
	if kind == "multipart/form-data" {
		u.takeSegment(multipart.NewReader(bytes.NewReader(raw), params["boundary"]))
	} else {
		u.takeCommand(string(raw))
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"media_id_string":"5"}`))}, nil
}

func (u *uploadX) takeCommand(raw string) {
	form, err := url.ParseQuery(raw)
	if err != nil {
		u.t.Fatalf("parse form: %v", err)
	}
	switch form.Get("command") {
	case "INIT":
		u.total = form.Get("total_bytes")
	case "FINALIZE":
		u.finalized = true
	}
}

func (u *uploadX) takeSegment(mr *multipart.Reader) {
	form, err := mr.ReadForm(mediaChunkSize * 2)
	if err != nil {
		u.t.Fatalf("read segment form: %v", err)
	}
	if got := form.Value["segment_index"][0]; got != strconv.Itoa(u.segments) {
		u.t.Errorf("segment_index %s, want %d", got, u.segments)
	}
	if u.segments == 0 {
		u.readFirst = u.media.Size() - int64(u.media.Len())
	}
	u.segments++
	f, err := form.File["media"][0].Open()
	if err != nil {
		u.t.Fatalf("open segment: %v", err)
	}
	b, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil {
		u.t.Fatalf("read segment: %v", err)
	}
	u.got = append(u.got, b...)
}

// TestUploadMediaSendsEveryByteInChunks checks x.com gets the whole media in
// order, in chunks it accepts, and that a chunk is sent before the next one is
// read, so a large video is not held in memory.
func TestUploadMediaSendsEveryByteInChunks(t *testing.T) {
	data := make([]byte, 2*mediaChunkSize+3)
	for i := range data {
		data[i] = byte(i % 251)
	}
	media := bytes.NewReader(data)
	x := &uploadX{t: t, media: media}
	c := NewClientFor(NewSessionWithClient(x, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
	if id, err := c.UploadMedia(media, media.Size(), "image/png"); err != nil || id != "5" {
		t.Fatalf("UploadMedia = %q, %v; want media id 5", id, err)
	}
	if !bytes.Equal(x.got, data) {
		t.Errorf("x.com got %d bytes that differ from the %d sent", len(x.got), len(data))
	}
	checkFields(t, []fieldCheck{
		{"segments", x.segments, 3},
		{"finalized", x.finalized, true},
		{"INIT total_bytes", x.total, strconv.Itoa(len(data))},
		{"bytes read before the first chunk was sent", x.readFirst, int64(mediaChunkSize)},
	})
}

// TestUploadMediaRefusesACutMedia checks a media shorter than its stated size
// is an error and is never finalized.
func TestUploadMediaRefusesACutMedia(t *testing.T) {
	media := bytes.NewReader([]byte("GIF89a"))
	x := &uploadX{t: t, media: media}
	c := NewClientFor(NewSessionWithClient(x, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
	if _, err := c.UploadMedia(media, media.Size()+1, "image/gif"); err == nil || x.finalized {
		t.Errorf("err %v, finalized %t; want an error and no FINALIZE", err, x.finalized)
	}
}
