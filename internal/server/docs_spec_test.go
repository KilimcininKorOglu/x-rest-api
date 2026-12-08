package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// updateDocsSpec rewrites the committed documentation copy of the OpenAPI
// document instead of comparing it. `make docs-spec` sets it.
var updateDocsSpec = flag.Bool("update", false, "rewrite docs/public/openapi.json from the route table")

// docsPublicDir holds the OpenAPI copies the documentation site serves.
const docsPublicDir = "../../docs/public"

// docsVersionLabel replaces the release version in the documentation copies,
// so a version bump does not change them and the site carries no version.
const docsVersionLabel = "latest"

// docsServer is the server the documentation copies point at: the default
// address of a local instance, because the site has no API of its own.
var docsServer = map[string]any{
	"url":         "http://localhost:8430",
	"description": "Your instance (default PORT 8430)",
}

// docsSpec builds the documentation copy of the /v1 document: indented,
// ending in a newline, labelled docsVersionLabel and pointed at docsServer.
func docsSpec() ([]byte, error) {
	d := v1Spec((&Server{}).v1Routes(), docsVersionLabel, "")
	d["servers"] = []any{docsServer}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("openapi: marshal docs spec: %w", err)
	}
	return append(b, '\n'), nil
}

// TestDocsSpecUpToDate fails when the route table changed and the
// documentation copy of the OpenAPI document was not regenerated with
// `make docs-spec`.
func TestDocsSpecUpToDate(t *testing.T) {
	want, err := docsSpec()
	if err != nil {
		t.Fatalf("docsSpec: %v", err)
	}
	path := filepath.Join(docsPublicDir, "openapi.json")
	if *updateDocsSpec {
		if err := writeFileAtomic(path, want); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run `make docs-spec`)", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date with the route table; run `make docs-spec`", path)
	}
}

// TestDocsSpecShape checks the documentation copy carries the fixed version
// label and the local server (the plan's requirement), never the release
// version or the relative "/" the running server uses.
func TestDocsSpecShape(t *testing.T) {
	b, err := docsSpec()
	if err != nil {
		t.Fatalf("docsSpec: %v", err)
	}
	var doc struct {
		Info    struct{ Version string }
		Servers []struct{ URL string }
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if doc.Info.Version != "latest" {
		t.Errorf("info.version = %q, want %q", doc.Info.Version, "latest")
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != "http://localhost:8430" {
		t.Errorf("servers = %+v, want one server http://localhost:8430", doc.Servers)
	}
	if !bytes.HasSuffix(b, []byte("}\n")) {
		t.Error("document does not end in a newline")
	}
}

// writeFileAtomic writes data to a temp file in path's directory, syncs it and
// renames it over path, so a reader never sees a half-written document.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".spec-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := writeSyncClose(tmp, data); err != nil {
		return errors.Join(err, os.Remove(name))
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return errors.Join(err, os.Remove(name))
	}
	if err := os.Rename(name, path); err != nil {
		return errors.Join(err, os.Remove(name))
	}
	return nil
}

// writeSyncClose writes data, syncs and closes f, returning every failure.
func writeSyncClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}
