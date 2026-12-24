package xapi

// Runtime query-id refresh. x.com rotates each op's queryId on web releases, so
// a static ops.json eventually 404s. FetchManifest reads the web client and
// extracts the live queryId/operationName pairs, which the server persists and
// feeds back via SetQueryIDs. features/variables stay from ops.json.

import (
	"context"
	"fmt"
	"regexp"
)

var (
	bundleURLRe = regexp.MustCompile(`https://abs\.twimg\.com/responsive-web/client-web[a-zA-Z-]*/(?:main|api)\.[0-9a-f]+\.js`)
	queryIDRe   = regexp.MustCompile(`queryId:"([^"]+)",operationName:"([^"]+)"`)
	// featureSwitches follows operationName in the same op-definition object; [^}]
	// keeps the match inside that object, and the flag list has no nested brackets.
	featSwitchRe = regexp.MustCompile(`operationName:"([^"]+)"[^}]*?featureSwitches:\[([^\]]*)\]`)
	quotedRe     = regexp.MustCompile(`"([^"]+)"`)
)

// bundleJS returns the JS text of the main and api bundles the home page lists.
func bundleJS(home string, fetch func(string) (string, error)) ([]string, error) {
	bundles := dedupeStrings(bundleURLRe.FindAllString(home, -1))
	if len(bundles) == 0 {
		return nil, fmt.Errorf("queryids: no client bundle URL found in home page")
	}
	return fetchBundles(bundles, fetch)
}

// fetchBundles fetches every bundle URL and fails on the first one it cannot read.
// A refresh built from part of the bundle set would replace the feature-flag map
// without the missing bundle's ops, so a partial result is never returned.
func fetchBundles(urls []string, fetch func(string) (string, error)) ([]string, error) {
	out := make([]string, 0, len(urls))
	for _, url := range urls {
		js, err := fetch(url)
		if err != nil {
			return nil, fmt.Errorf("queryids: fetch bundle %s: %w", url, err)
		}
		out = append(out, js)
	}
	return out, nil
}

// FetchManifest returns the queryId overrides and the per-op feature-flag names
// from the main and api bundles, from every lazy chunk the home page lists and
// from the X Calls and XChat apps' assets (embed.go; a failure there is only
// logged).
// The main and api bundles win where they and a chunk declare the same op.
// Chunks already scanned by an earlier refresh are not downloaded again. The
// end of ctx ends every download.
func (s *Session) FetchManifest(ctx context.Context) (map[string]string, map[string][]string, error) {
	fetch := func(url string) (string, error) { return s.fetchAsset(ctx, url) }
	home, err := s.fetchHome(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("queryids: fetch home: %w", err)
	}
	js, err := bundleJS(home, fetch)
	if err != nil {
		return nil, nil, err
	}
	ids := scanQueryIDs(js)
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("queryids: no queryId/operationName pairs found in bundle(s)")
	}
	cm, err := parseChunkMap(home)
	if err != nil {
		return nil, nil, fmt.Errorf("queryids: %w", err)
	}
	// A failed refresh ends the run too, or failures in a row would keep the
	// chunks of every release between them.
	defer s.chunks.endRun()
	scans, err := s.chunks.scanAll(cm.urls(), fetch)
	if err != nil {
		return nil, nil, err
	}
	scans = withEmbeds(scans, embedApps, func(manifest string) ([]chunkScan, error) {
		return s.chunks.embedScans(manifest, fetch)
	})
	outIDs, outFeats := combineManifest(ids, scanFeatureSwitches(js), scans)
	return outIDs, outFeats, nil
}

// scanQueryIDs extracts operationName -> queryId from the bundle texts.
func scanQueryIDs(bundles []string) map[string]string {
	ids := map[string]string{}
	for _, js := range bundles {
		for _, m := range queryIDRe.FindAllStringSubmatch(js, -1) {
			ids[m[2]] = m[1] // operationName -> queryId
		}
	}
	return ids
}

// scanFeatureSwitches extracts operationName -> [feature flag names] from the
// bundle texts, reading the featureSwitches list x.com attaches to each op.
func scanFeatureSwitches(bundles []string) map[string][]string {
	out := map[string][]string{}
	for _, js := range bundles {
		for _, m := range featSwitchRe.FindAllStringSubmatch(js, -1) {
			op := m[1]
			if _, seen := out[op]; seen {
				continue
			}
			var flags []string
			for _, q := range quotedRe.FindAllStringSubmatch(m[2], -1) {
				flags = append(flags, q[1])
			}
			if len(flags) > 0 {
				out[op] = flags
			}
		}
	}
	return out
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
