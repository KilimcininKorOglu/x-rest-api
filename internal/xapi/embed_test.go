package xapi

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

// callsBase is a public path of the form the X Calls manifest carries.
const callsBase = "https://abs.twimg.com/x-web/xcalls/embed/0123abcd/"

// callsManifest builds a manifest with the given public path and assets.
func callsManifest(base string, sync, async string) string {
	return `{"id":"xcalls","metaData":{"publicPath":"` + base + `"},"exposes":[{"name":"mount","assets":{"js":{"sync":[` + sync + `],"async":[` + async + `]}}}]}`
}

// TestScanRelayIDsBackticks checks the Relay request form the X Calls app
// writes, with backtick strings, next to the double-quoted form the web client
// chunks use.
func TestScanRelayIDsBackticks(t *testing.T) {
	js := "a={params:{id:`calls1`,metadata:{},name:`scheduledCallsApiList`,operationKind:`query`,text:null}};" +
		"b={params:{id:`calls2`,metadata:{note:`a}b`},name:`scheduledCallsApiCancel`,operationKind:`mutation`}};" +
		`c={params:{id:"web1",metadata:{},name:"CommunityQuery",operationKind:"query"}}`
	want := map[string]string{
		"scheduledCallsApiList":   "calls1",
		"scheduledCallsApiCancel": "calls2",
		"CommunityQuery":          "web1",
	}
	if got := scanRelayIDs(js); !maps.Equal(got, want) {
		t.Errorf("scanRelayIDs = %v, want %v", got, want)
	}
}

// TestParseEmbedManifest checks every sync and async asset becomes a URL under
// the public path, once each.
func TestParseEmbedManifest(t *testing.T) {
	body := callsManifest(callsBase, `"assets/mount-Ab1.js","assets/dist-Cd2.js"`, `"assets/en-Ef3.js","assets/dist-Cd2.js"`)
	got, err := parseEmbedManifest(body)
	if err != nil {
		t.Fatalf("parseEmbedManifest: %v", err)
	}
	want := []string{callsBase + "assets/mount-Ab1.js", callsBase + "assets/dist-Cd2.js", callsBase + "assets/en-Ef3.js"}
	if !slices.Equal(got, want) {
		t.Errorf("urls = %v, want %v", got, want)
	}
}

// TestParseEmbedManifestRefusesForeignPaths checks the refresh never downloads
// from a place the manifest names outside x.com's asset host: the manifest is
// read from the network, so a changed or forged one must not redirect it.
func TestParseEmbedManifestRefusesForeignPaths(t *testing.T) {
	bodies := map[string]string{
		"other host":       callsManifest("https://evil.example.com/x-web/", `"assets/a-1.js"`, ``),
		"plain http":       callsManifest("http://abs.twimg.com/x-web/xcalls/", `"assets/a-1.js"`, ``),
		"host prefix":      callsManifest("https://abs.twimg.com.evil.example.com/x-web/", `"assets/a-1.js"`, ``),
		"dot dot in base":  callsManifest("https://abs.twimg.com/x-web/../other/", `"assets/a-1.js"`, ``),
		"no slash at end":  callsManifest("https://abs.twimg.com/x-web/xcalls", `"assets/a-1.js"`, ``),
		"dot dot in asset": callsManifest(callsBase, `"assets/../../a-1.js"`, ``),
		"absolute asset":   callsManifest(callsBase, `"https://evil.example.com/a.js"`, ``),
		"not js":           callsManifest(callsBase, `"assets/style.css"`, ``),
		"no assets":        callsManifest(callsBase, ``, ``),
		"not json":         `<html>blocked</html>`,
	}
	for name, body := range bodies {
		if urls, err := parseEmbedManifest(body); err == nil {
			t.Errorf("%s: parseEmbedManifest = %v, want an error", name, urls)
		}
	}
}

// TestEmbedScansReadEveryAsset checks the app scan reads the manifest, then
// each asset, and returns the ops the assets declare.
func TestEmbedScansReadEveryAsset(t *testing.T) {
	files := map[string]string{
		callsManifestURL:            callsManifest(callsBase, `"assets/a-1.js"`, `"assets/b-2.js"`),
		callsBase + "assets/a-1.js": "x={params:{id:`q1`,metadata:{},name:`scheduledCallsApiList`,operationKind:`query`}}",
		callsBase + "assets/b-2.js": "y={params:{id:`q2`,metadata:{},name:`externalCalendarLinksList`,operationKind:`query`}}",
	}
	var c chunkCache
	scans, err := c.embedScans(callsManifestURL, func(u string) (string, error) {
		if body, ok := files[u]; ok {
			return body, nil
		}
		return "", errors.New("unexpected URL " + u)
	})
	if err != nil {
		t.Fatalf("embedScans: %v", err)
	}
	ids, _ := mergeChunkScans(scans)
	want := map[string]string{"scheduledCallsApiList": "q1", "externalCalendarLinksList": "q2"}
	if !maps.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

// TestWithEmbedKeepsChunksOnFailure checks a failed app scan leaves the web
// client's chunk scans as they are, so the rest of the refresh is still saved,
// and a successful one adds its scans.
func TestWithEmbedKeepsChunksOnFailure(t *testing.T) {
	web := []chunkScan{{ids: map[string]string{"CommunityQuery": "w1"}}}
	got := withEmbed(web, "X Calls", func() ([]chunkScan, error) { return nil, errors.New("manifest 403") })
	if len(got) != 1 || got[0].ids["CommunityQuery"] != "w1" {
		t.Errorf("after a failed app scan = %v, want the web scans only", got)
	}
	app := chunkScan{ids: map[string]string{"scheduledCallsApiList": "c1"}}
	got = withEmbed(web, "X Calls", func() ([]chunkScan, error) { return []chunkScan{app}, nil })
	ids, _ := mergeChunkScans(got)
	if want := map[string]string{"CommunityQuery": "w1", "scheduledCallsApiList": "c1"}; !maps.Equal(ids, want) {
		t.Errorf("after an app scan = %v, want %v", ids, want)
	}
}

// TestWithEmbedLetsWebChunksWin checks an op the X Calls app names like a web
// chunk op (measured: viewerQuery, with another query) keeps the web chunk's
// queryId, instead of both being dropped as a conflict, and never takes the
// app's feature list for the other query, while the app's own ops are still
// added.
func TestWithEmbedLetsWebChunksWin(t *testing.T) {
	web := []chunkScan{{ids: map[string]string{"viewerQuery": "w1"}, feats: map[string][]string{}}}
	app := chunkScan{
		ids:   map[string]string{"viewerQuery": "c1", "scheduledCallsApiList": "c2"},
		feats: map[string][]string{"viewerQuery": {"app_flag"}},
	}
	ids, feats := mergeChunkScans(withEmbed(web, "X Calls", func() ([]chunkScan, error) { return []chunkScan{app}, nil }))
	if want := map[string]string{"viewerQuery": "w1", "scheduledCallsApiList": "c2"}; !maps.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if got, ok := feats["viewerQuery"]; ok {
		t.Errorf("viewerQuery flags = %v, want none: the app's list belongs to another query", got)
	}
}

// TestEmbedAppsScanXChat checks the refresh scans the XChat app as well as X
// Calls, because the XChat status route's op lives only there, and scans X
// Calls first, so the calendar ops keep the X Calls app's queryIds.
func TestEmbedAppsScanXChat(t *testing.T) {
	var manifests []string
	for _, a := range embedApps {
		manifests = append(manifests, a.manifest)
	}
	if want := []string{"https://call.x.com/embed-v1.json", "https://chat.x.com/embed-v1.json"}; !slices.Equal(manifests, want) {
		t.Errorf("embedApps manifests = %v, want %v", manifests, want)
	}
}

// TestWithEmbedsKeepsAppsApart checks one app that cannot be read leaves the
// other app's scans in, and an op both apps declare keeps the first app's id.
func TestWithEmbedsKeepsAppsApart(t *testing.T) {
	web := []chunkScan{{ids: map[string]string{"CommunityQuery": "w1"}}}
	apps := []embedApp{{name: "A", manifest: "https://a.example.com/m.json"}, {name: "B", manifest: "https://b.example.com/m.json"}}
	replies := map[string][]chunkScan{
		"https://b.example.com/m.json": {{ids: map[string]string{"GetPublicKeysQuery": "b1"}}},
	}
	scan := func(m string) ([]chunkScan, error) {
		if s, ok := replies[m]; ok {
			return s, nil
		}
		return nil, errors.New("manifest 403")
	}
	ids, _ := mergeChunkScans(withEmbeds(web, apps, scan))
	if want := map[string]string{"CommunityQuery": "w1", "GetPublicKeysQuery": "b1"}; !maps.Equal(ids, want) {
		t.Errorf("first app failing: ids = %v, want %v", ids, want)
	}
	replies["https://a.example.com/m.json"] = []chunkScan{{ids: map[string]string{"xCallsJoinCall": "a1"}}}
	replies["https://b.example.com/m.json"] = []chunkScan{{ids: map[string]string{"xCallsJoinCall": "b2", "GetPublicKeysQuery": "b1"}}}
	ids, _ = mergeChunkScans(withEmbeds(web, apps, scan))
	if want := map[string]string{"CommunityQuery": "w1", "xCallsJoinCall": "a1", "GetPublicKeysQuery": "b1"}; !maps.Equal(ids, want) {
		t.Errorf("both apps: ids = %v, want %v", ids, want)
	}
}

// TestScanKotlinIDs checks the XChat app's operation class form: a 22-char id
// next to an op name whose GraphQL document is in the same file. An error name
// in the same pair form (measured: PersistedQueryNotSupported) has no document
// and is left out, and so is an id of another length.
func TestScanKotlinIDs(t *testing.T) {
	js := "function K(){this.a=`AbCdEfGhIjKlMnOpQrSt_-`,this.b=`GetPublicKeysQuery`}" +
		"K.prototype.d=function(){return`query GetPublicKeysQuery($ids: [NumericString!]!) { x }`};" +
		"function D(){this.c=`ZyXwVuTsRqPoNmLkJiHg12`,this.d=`DmSettingsQuery`}D.prototype.d=function(){return`query DmSettingsQuery { y }`};" +
		"var e=[`QqQqQqQqQqQqQqQqQqQqQq`,this.e=`PersistedQueryNotSupported`];" +
		"function S(){this.f=`short123`,this.g=`ShortQuery`}S.prototype.d=function(){return`query ShortQuery { z }`}"
	want := map[string]string{"GetPublicKeysQuery": "AbCdEfGhIjKlMnOpQrSt_-", "DmSettingsQuery": "ZyXwVuTsRqPoNmLkJiHg12"}
	if got := scanChunk(js).ids; !maps.Equal(got, want) {
		t.Errorf("scanChunk ids = %v, want %v", got, want)
	}
}
