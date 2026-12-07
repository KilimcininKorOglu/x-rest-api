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

// updateDocsSpec rewrites the committed documentation copies of the OpenAPI
// documents instead of comparing them. `make docs-spec` sets it.
var updateDocsSpec = flag.Bool("update", false, "rewrite docs/public/openapi*.json from the route tables")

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

// docsSpecs builds the documentation copies of the /v1 and /2 documents:
// indented, ending in a newline, labelled docsVersionLabel and pointed at
// docsServer.
func docsSpecs() (v1, v2 []byte, err error) {
	d1 := v1Spec((&Server{}).v1Routes(), docsVersionLabel, "")
	d2 := v2Document(docsVersionLabel)
	out := make([][]byte, 2)
	for i, d := range []map[string]any{d1, d2} {
		d["servers"] = []any{docsServer}
		b, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return nil, nil, fmt.Errorf("openapi: marshal docs spec: %w", err)
		}
		out[i] = append(b, '\n')
	}
	return out[0], out[1], nil
}

// TestDocsSpecUpToDate fails when a route table changed and the documentation
// copies of the OpenAPI documents were not regenerated with `make docs-spec`.
func TestDocsSpecUpToDate(t *testing.T) {
	v1, v2, err := docsSpecs()
	if err != nil {
		t.Fatalf("docsSpecs: %v", err)
	}
	files := map[string][]byte{"openapi.json": v1, "openapi-v2.json": v2}
	for name, want := range files {
		path := filepath.Join(docsPublicDir, name)
		if *updateDocsSpec {
			if err := writeFileAtomic(path, want); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v (run `make docs-spec`)", path, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date with the route table; run `make docs-spec`", path)
		}
	}
}

// TestDocsSpecsShape checks the documentation copies carry the fixed version
// label and the local server (the plan's requirement), never the release
// version or the relative "/" the running server uses.
func TestDocsSpecsShape(t *testing.T) {
	v1, v2, err := docsSpecs()
	if err != nil {
		t.Fatalf("docsSpecs: %v", err)
	}
	for name, b := range map[string][]byte{"v1": v1, "v2": v2} {
		var doc struct {
			Info    struct{ Version string }
			Servers []struct{ URL string }
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatalf("%s: not valid JSON: %v", name, err)
		}
		if doc.Info.Version != "latest" {
			t.Errorf("%s: info.version = %q, want %q", name, doc.Info.Version, "latest")
		}
		if len(doc.Servers) != 1 || doc.Servers[0].URL != "http://localhost:8430" {
			t.Errorf("%s: servers = %+v, want one server http://localhost:8430", name, doc.Servers)
		}
		if !bytes.HasSuffix(b, []byte("}\n")) {
			t.Errorf("%s: document does not end in a newline", name)
		}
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
