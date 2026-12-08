package httpcache

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// captureLog redirects the standard logger into a buffer for one test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// testFS wraps a MapFS so one file cannot be read, opened files fail to close,
// or opened files are not seekable.
type testFS struct {
	fstest.MapFS
	failRead string
	closeErr error
	plain    bool
}

var errUnreadable = errors.New("unreadable")

func (f testFS) ReadFile(name string) ([]byte, error) {
	if name == f.failRead {
		return nil, errUnreadable
	}
	return f.MapFS.ReadFile(name)
}

func (f testFS) Open(name string) (fs.File, error) {
	if name == f.failRead {
		return nil, errUnreadable
	}
	file, err := f.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	if f.plain {
		return plainFile{File: file, closeErr: f.closeErr}, nil
	}
	return seekFile{ReadSeeker: file.(io.ReadSeeker), file: file, closeErr: f.closeErr}, nil
}

// plainFile is an fs.File without Seek whose Close fails on demand.
type plainFile struct {
	fs.File
	closeErr error
}

func (p plainFile) Close() error { return p.closeErr }

// seekFile is a seekable fs.File whose Close fails on demand.
type seekFile struct {
	io.ReadSeeker
	file     fs.File
	closeErr error
}

func (s seekFile) Stat() (fs.FileInfo, error) { return s.file.Stat() }
func (s seekFile) Close() error               { return s.closeErr }

var errClose = errors.New("close failed")

// TestReadSeekerReportsCloseError checks a non-seekable file whose close fails
// is not served, instead of losing the close error.
func TestReadSeekerReportsCloseError(t *testing.T) {
	h := &fsHandler{fsys: testFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("alpha")}}, plain: true, closeErr: errClose}}
	rs, err := h.readSeeker("a.txt")
	if !errors.Is(err, errClose) || rs != nil {
		t.Errorf("readSeeker = %v, %v; want nil and the close error", rs, err)
	}
}

// TestServeLogsCloseError checks a seekable file is served whole and a failed
// close after serving is logged with the file name.
func TestServeLogsCloseError(t *testing.T) {
	h := FS(testFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("alpha")}}, closeErr: errClose}, Asset)
	buf := captureLog(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a.txt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "alpha" {
		t.Errorf("response = %d %q, want 200 alpha", rec.Code, rec.Body.String())
	}
	if !strings.Contains(buf.String(), "close a.txt") {
		t.Errorf("log = %q, want the failed close of a.txt", buf.String())
	}
}

// TestFSLogsUnreadableFile checks a file that cannot be hashed at startup is
// logged and answers 404, while its readable neighbour is still served.
func TestFSLogsUnreadableFile(t *testing.T) {
	buf := captureLog(t)
	h := FS(testFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("alpha")}, "b.txt": {Data: []byte("beta")}}, failRead: "b.txt"}, Asset)
	if !strings.Contains(buf.String(), "read b.txt") {
		t.Errorf("log = %q, want the unreadable b.txt", buf.String())
	}
	for path, want := range map[string]int{"/a.txt": http.StatusOK, "/b.txt": http.StatusNotFound} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}

// TestVersionLogsMissingFile checks an asset that cannot be read gives no
// version and is logged, so a template URL without ?v= is traceable.
func TestVersionLogsMissingFile(t *testing.T) {
	buf := captureLog(t)
	if v := Version(fstest.MapFS{}, "missing.css"); v != "" {
		t.Errorf("Version = %q, want empty", v)
	}
	if !strings.Contains(buf.String(), "version missing.css") {
		t.Errorf("log = %q, want the missing file", buf.String())
	}
}

// failWriter is a ResponseWriter whose body write fails.
type failWriter struct{ header http.Header }

func (f *failWriter) Header() http.Header       { return f.header }
func (f *failWriter) WriteHeader(int)           {}
func (f *failWriter) Write([]byte) (int, error) { return 0, errors.New("client gone") }

// TestBytesLogsWriteError checks a body write the client never receives is
// logged with the request path.
func TestBytesLogsWriteError(t *testing.T) {
	buf := captureLog(t)
	w := &failWriter{header: http.Header{}}
	Bytes([]byte("{}"), "application/json", ShortLived)(w, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if !strings.Contains(buf.String(), "write /openapi.json") {
		t.Errorf("log = %q, want the failed write of /openapi.json", buf.String())
	}
}
