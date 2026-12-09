package xapi

// X Calls app scan for the queryId refresh. x.com/i/calls is a separate app the
// web client loads from call.x.com, so its GraphQL ops (scheduledCallsApi*,
// externalCalendarLinks*) are in none of the web client's bundles or chunks.
// The app's manifest lists its JS assets; each is scanned like a lazy chunk.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
)

// callsManifestURL is the X Calls app manifest the web client reads.
const callsManifestURL = "https://call.x.com/embed-v1.json"

// callsAssetBase is the only place the app's assets are taken from, so a
// manifest x.com changes or a forged one cannot point the refresh elsewhere.
const callsAssetBase = "https://abs.twimg.com/x-web/"

// callsAssetRe is the form of an asset path in the manifest.
var callsAssetRe = regexp.MustCompile(`^assets/[A-Za-z0-9_.-]+\.js$`)

// embedManifest is the part of the manifest that names the app's JS assets.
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
// public path outside callsAssetBase, an asset path of another form or a
// manifest with no asset fails the parse.
func parseEmbedManifest(body string) ([]string, error) {
	var m embedManifest
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return nil, fmt.Errorf("calls manifest: %w", err)
	}
	base := m.MetaData.PublicPath
	if !strings.HasPrefix(base, callsAssetBase) || !strings.HasSuffix(base, "/") || strings.Contains(base, "..") {
		return nil, fmt.Errorf("calls manifest: public path %q is not under %s", base, callsAssetBase)
	}
	var paths []string
	for _, e := range m.Exposes {
		paths = append(paths, e.Assets.JS.Sync...)
		paths = append(paths, e.Assets.JS.Async...)
	}
	paths = dedupeStrings(paths)
	if len(paths) == 0 {
		return nil, errors.New("calls manifest: no JS asset listed")
	}
	urls := make([]string, 0, len(paths))
	for _, p := range paths {
		if !callsAssetRe.MatchString(p) {
			return nil, fmt.Errorf("calls manifest: asset path %q has an unexpected form", p)
		}
		urls = append(urls, base+p)
	}
	return urls, nil
}

// embedScans scans every asset of the X Calls app, through the chunk cache.
func (c *chunkCache) embedScans(fetch func(string) (string, error)) ([]chunkScan, error) {
	body, err := fetch(callsManifestURL)
	if err != nil {
		return nil, fmt.Errorf("calls manifest: %w", err)
	}
	urls, err := parseEmbedManifest(body)
	if err != nil {
		return nil, err
	}
	return c.scanAll(urls, fetch)
}

// withEmbed adds the X Calls app scans to the chunk scans. The app is one
// feature among hundreds, so a failure there is logged and the refresh goes on
// without it; the app's ops keep their current queryIds. The app and the web
// client name some ops alike with other queries (viewerQuery), so an op a web
// chunk declares keeps the web chunk's queryId and the app's one is dropped.
func withEmbed(scans []chunkScan, embed func() ([]chunkScan, error)) []chunkScan {
	more, err := embed()
	if err != nil {
		log.Printf("queryids: X Calls app not scanned, its ops keep their current queryIds: %v", err)
		return scans
	}
	web := map[string]bool{}
	for _, s := range scans {
		for op := range s.ids {
			web[op] = true
		}
	}
	for _, s := range more {
		scans = append(scans, s.without(web))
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
