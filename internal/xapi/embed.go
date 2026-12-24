package xapi

// Separate app scans for the queryId refresh. x.com/i/calls and XChat are
// separate apps the web client loads from call.x.com and chat.x.com, so their
// GraphQL ops (scheduledCallsApi*, externalCalendarLinks*, GetPublicKeysQuery)
// are in none of the web client's bundles or chunks. Each app's manifest lists
// its JS assets; each asset is scanned like a lazy chunk.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"x-rest-api/internal/logging"
)

// The app manifests the web client reads.
const (
	callsManifestURL = "https://call.x.com/embed-v1.json"
	chatManifestURL  = "https://chat.x.com/embed-v1.json"
)

// embedApp is one separate app the refresh scans.
type embedApp struct {
	name     string
	manifest string
}

// embedApps are scanned in this order; an op two apps declare keeps the
// queryId of the app scanned first.
var embedApps = []embedApp{
	{name: "X Calls", manifest: callsManifestURL},
	{name: "XChat", manifest: chatManifestURL},
}

// embedAssetBase is the only place the apps' assets are taken from, so a
// manifest x.com changes or a forged one cannot point the refresh elsewhere.
const embedAssetBase = "https://abs.twimg.com/x-web/"

// embedAssetRe is the form of an asset path in a manifest.
var embedAssetRe = regexp.MustCompile(`^assets/[A-Za-z0-9_.-]+\.js$`)

// embedManifest is the part of a manifest that names the app's JS assets.
type embedManifest struct {
	MetaData struct {
		PublicPath string `json:"publicPath"`
	} `json:"metaData"`
	Exposes []struct {
		Assets struct {
			JS struct {
				Sync  []string `json:"sync"`
				Async []string `json:"async"`
			} `json:"js"`
		} `json:"assets"`
	} `json:"exposes"`
}

// parseEmbedManifest returns the URL of every JS asset the manifest lists. A
// public path outside embedAssetBase, an asset path of another form or a
// manifest with no asset fails the parse.
func parseEmbedManifest(body string) ([]string, error) {
	var m embedManifest
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return nil, fmt.Errorf("app manifest: %w", err)
	}
	base := m.MetaData.PublicPath
	if !strings.HasPrefix(base, embedAssetBase) || !strings.HasSuffix(base, "/") || strings.Contains(base, "..") {
		return nil, fmt.Errorf("app manifest: public path %q is not under %s", base, embedAssetBase)
	}
	var paths []string
	for _, e := range m.Exposes {
		paths = append(paths, e.Assets.JS.Sync...)
		paths = append(paths, e.Assets.JS.Async...)
	}
	paths = dedupeStrings(paths)
	if len(paths) == 0 {
		return nil, errors.New("app manifest: no JS asset listed")
	}
	urls := make([]string, 0, len(paths))
	for _, p := range paths {
		if !embedAssetRe.MatchString(p) {
			return nil, fmt.Errorf("app manifest: asset path %q has an unexpected form", p)
		}
		urls = append(urls, base+p)
	}
	return urls, nil
}

// embedScans scans every asset of the app whose manifest is at manifest,
// through the chunk cache.
func (c *chunkCache) embedScans(manifest string, fetch func(string) (string, error)) ([]chunkScan, error) {
	body, err := fetch(manifest)
	if err != nil {
		return nil, fmt.Errorf("app manifest: %w", err)
	}
	urls, err := parseEmbedManifest(body)
	if err != nil {
		return nil, err
	}
	return c.scanAll(urls, fetch)
}

// withEmbeds adds the scans of every app in apps, one app at a time through
// withEmbed, so an app that cannot be read leaves the other apps' scans.
func withEmbeds(scans []chunkScan, apps []embedApp, scan func(manifest string) ([]chunkScan, error)) []chunkScan {
	for _, app := range apps {
		scans = withEmbed(scans, app.name, func() ([]chunkScan, error) { return scan(app.manifest) })
	}
	return scans
}

// withEmbed adds one app's scans to the scans read so far. An app is one
// feature among hundreds, so a failure there is logged and the refresh goes on
// without it; the app's ops keep their current queryIds. The apps and the web
// client name some ops alike with other queries (viewerQuery), so an op the
// scans so far declare keeps its queryId and the app's one is dropped.
func withEmbed(scans []chunkScan, name string, embed func() ([]chunkScan, error)) []chunkScan {
	more, err := embed()
	if err != nil {
		logging.Warnf(context.Background(), "queryids: %s app not scanned, its ops keep their current queryIds: %v", name, err)
		return scans
	}
	seen := map[string]bool{}
	for _, s := range scans {
		for op := range s.ids {
			seen[op] = true
		}
	}
	for _, s := range more {
		scans = append(scans, s.without(seen))
	}
	return scans
}

// without returns the scan with the ops in drop left out.
func (s chunkScan) without(drop map[string]bool) chunkScan {
	out := chunkScan{ids: map[string]string{}, feats: map[string][]string{}}
	for op, id := range s.ids {
		if !drop[op] {
			out.ids[op] = id
		}
	}
	for op, f := range s.feats {
		if !drop[op] {
			out.feats[op] = f
		}
	}
	return out
}
