package xapi

// Lazy chunk scan for the queryId refresh. The main and api bundles declare
// only part of the web client's GraphQL operations; the rest (lists, bookmarks,
// communities, Grok and more) live in lazy chunks the browser loads on demand.
// The home page carries the chunk URL builder, so every chunk URL can be built
// and each chunk scanned for queryIds like the main bundle.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"x-rest-api/internal/logging"
)

// chunkBase is the directory the web client loads its lazy chunks from.
const chunkBase = "https://abs.twimg.com/responsive-web/client-web/"

// chunkWorkers is how many chunks download at the same time.
const chunkWorkers = 8

var (
	// chunkMapRe matches the chunk URL builder in the home page:
	//   (({<id>:"<name>",...})[e]||e)+"."+({<id>:"<hash>",...})[e]+"a.js"
	// The first object names some chunks; a chunk without a name uses its id.
	chunkMapRe = regexp.MustCompile(`\(\(\{([^{}]*)\}\)\[\w+\]\|\|\w+\)\+"\."\+\(\{([^{}]*)\}\)\[\w+\]\+"a\.js"`)
	// chunkEntryRe matches one table entry. The minifier writes a round chunk id
	// in exponent form (1e3 for 1000, 9e3 for 9000), so the key takes one too.
	chunkEntryRe = regexp.MustCompile(`(\d+(?:e\d+)?):"([^"]*)"`)
	// chunkHashRe is the URL-safe set a chunk hash is made of; it is not always hex.
	chunkHashRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// relayHeadRe and relayNameRe match a Relay request object, which carries a
	// persisted query id: params:{id:"<id>",metadata:<value>,name:"<op>",...}.
	// The X Calls and XChat apps (embed.go) write the same strings with backticks.
	relayHeadRe = regexp.MustCompile("params:\\{id:[\"`]([^\"`]+)[\"`],metadata:")
	relayNameRe = regexp.MustCompile("^,name:[\"`]([^\"`]+)[\"`]")
	// kotlinIDRe matches the id and name fields of an operation class in the
	// XChat app (embed.go), which is Kotlin compiled to JS:
	// this.a=`<22-char id>`,this.b=`<op>`.
	kotlinIDRe = regexp.MustCompile("`([A-Za-z0-9_-]{22})`,this\\.[A-Za-z0-9_$]+=`([A-Za-z_][A-Za-z0-9_]*)`")
	// gqlDocRe matches the head of a GraphQL document and captures its name.
	gqlDocRe = regexp.MustCompile(`(?:query|mutation|subscription) ([A-Za-z_][A-Za-z0-9_]*)[ ({]`)
)

// chunkMap is the parsed chunk URL builder: chunk ids in the hash table's order,
// with each chunk's hash and, when it has one, its name.
type chunkMap struct {
	ids    []string
	names  map[string]string
	hashes map[string]string
}

// parseChunkMap reads the chunk URL builder from the home page.
func parseChunkMap(home string) (chunkMap, error) {
	m := chunkMapRe.FindStringSubmatch(home)
	if m == nil {
		return chunkMap{}, errors.New("chunk URL map not found in home page")
	}
	cm := chunkMap{names: map[string]string{}, hashes: map[string]string{}}
	err := readChunkEntries(m[1], func(id, name string) { cm.names[id] = name })
	if err != nil {
		return chunkMap{}, err
	}
	if err := cm.readHashes(m[2]); err != nil {
		return chunkMap{}, err
	}
	return cm, nil
}

// readHashes fills the hash table. A hash outside the URL-safe set, or a chunk
// listed twice, is an error: either would load a chunk the page did not mean.
func (cm *chunkMap) readHashes(table string) error {
	for _, e := range chunkEntryRe.FindAllStringSubmatch(table, -1) {
		id, err := chunkID(e[1])
		if err != nil {
			return err
		}
		if _, dup := cm.hashes[id]; dup {
			return fmt.Errorf("chunk map lists chunk %s twice", id)
		}
		if !chunkHashRe.MatchString(e[2]) {
			return fmt.Errorf("chunk map hash %q of chunk %s is not URL-safe", e[2], id)
		}
		cm.ids = append(cm.ids, id)
		cm.hashes[id] = e[2]
	}
	if len(cm.ids) == 0 {
		return errors.New("chunk map lists no chunks")
	}
	return nil
}

// idOf returns the id of the one chunk named name.
func (cm chunkMap) idOf(name string) (string, error) {
	var ids []string
	for id, n := range cm.names {
		if n == name {
			ids = append(ids, id)
		}
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("want one chunk named %s, found %d", name, len(ids))
	}
	if _, ok := cm.hashes[ids[0]]; !ok {
		return "", fmt.Errorf("chunk %s (%s) has no hash", name, ids[0])
	}
	return ids[0], nil
}

// readChunkEntries calls add with the decimal id and value of every entry in
// one table of the chunk URL builder.
func readChunkEntries(table string, add func(id, value string)) error {
	for _, e := range chunkEntryRe.FindAllStringSubmatch(table, -1) {
		id, err := chunkID(e[1])
		if err != nil {
			return err
		}
		add(id, e[2])
	}
	return nil
}

// maxChunkIDExp bounds the exponent of a chunk id. Real ids stay in the
// thousands; a larger exponent would only build a long, useless id.
const maxChunkIDExp = 6

// chunkID turns a table key into the decimal id the web client puts in a chunk
// URL: 1e3 becomes 1000 and 12e3 becomes 12000.
func chunkID(key string) (string, error) {
	mant, exp, ok := strings.Cut(key, "e")
	if !ok {
		return key, nil
	}
	n, err := strconv.Atoi(exp)
	if err != nil || n > maxChunkIDExp {
		return "", fmt.Errorf("chunk id %q out of range", key)
	}
	return mant + strings.Repeat("0", n), nil
}

// url builds the URL of chunk id the way the web client does.
func (cm chunkMap) url(id string) string {
	name, ok := cm.names[id]
	if !ok {
		name = id
	}
	return chunkBase + name + "." + cm.hashes[id] + "a.js"
}

// urls returns the URL of every chunk in the map.
func (cm chunkMap) urls() []string {
	out := make([]string, 0, len(cm.ids))
	for _, id := range cm.ids {
		out = append(out, cm.url(id))
	}
	return out
}

// chunkScan is what one chunk declares: operationName -> queryId and
// operationName -> feature-flag names.
type chunkScan struct {
	ids   map[string]string
	feats map[string][]string
}

// scanChunk reads every queryId form from a chunk: the GraphQL op objects the
// main bundle uses, the Relay request objects and the XChat app's operation
// classes.
func scanChunk(js string) chunkScan {
	ids := scanKotlinIDs(js)
	maps.Copy(ids, scanRelayIDs(js))
	maps.Copy(ids, scanQueryIDs([]string{js}))
	return chunkScan{ids: ids, feats: scanFeatureSwitches([]string{js})}
}

// scanKotlinIDs extracts operationName -> persisted query id from the XChat
// app's operation classes. A class carries its GraphQL document too, so a pair
// whose name has no document in the same file is not an op and is left out
// (measured: an error name, PersistedQueryNotSupported, fits the pair form).
func scanKotlinIDs(js string) map[string]string {
	ids := map[string]string{}
	pairs := kotlinIDRe.FindAllStringSubmatch(js, -1)
	if len(pairs) == 0 {
		return ids
	}
	docs := map[string]bool{}
	for _, m := range gqlDocRe.FindAllStringSubmatch(js, -1) {
		docs[m[1]] = true
	}
	for _, m := range pairs {
		if docs[m[2]] {
			ids[m[2]] = m[1]
		}
	}
	return ids
}

// scanRelayIDs extracts operationName -> persisted query id from Relay request
// objects. metadata is an object literal, which may nest, or a variable name.
func scanRelayIDs(js string) map[string]string {
	ids := map[string]string{}
	for _, loc := range relayHeadRe.FindAllStringSubmatchIndex(js, -1) {
		rest := js[loc[1]:]
		n := skipJSValue(rest)
		if n < 0 {
			continue
		}
		if m := relayNameRe.FindStringSubmatch(rest[n:]); m != nil {
			ids[m[1]] = js[loc[2]:loc[3]]
		}
	}
	return ids
}

// skipJSValue returns the length of the object literal or identifier at the
// start of s, or -1 when s starts with neither or the object never closes.
func skipJSValue(s string) int {
	if len(s) > 0 && s[0] == '{' {
		return skipObject(s)
	}
	i := 0
	for i < len(s) && isIdentByte(s[i]) {
		i++
	}
	if i == 0 {
		return -1
	}
	return i
}

// skipObject returns the length of the object literal at the start of s,
// counting nested braces and skipping braces inside strings, or -1 when the
// object never closes.
func skipObject(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\'', '`':
			if i = skipString(s, i); i < 0 {
				return -1
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// skipString returns the index of the quote that closes the string opening at
// s[i], or -1 when the string never closes.
func skipString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j
		}
	}
	return -1
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// chunkCache keeps each chunk's scan by URL. A chunk URL carries the chunk's
// content hash, so a URL scanned once never needs a second download.
type chunkCache struct {
	mu    sync.Mutex
	scans map[string]cachedScan
	run   int // counts the refreshes
}

// cachedScan is one chunk's scan and the last refresh that used it.
type cachedScan struct {
	chunkScan
	run int
}

func (c *chunkCache) get(url string) (chunkScan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.scans[url]
	if ok {
		c.scans[url] = cachedScan{s.chunkScan, c.run}
	}
	return s.chunkScan, ok
}

func (c *chunkCache) put(url string, s chunkScan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scans == nil {
		c.scans = map[string]cachedScan{}
	}
	c.scans[url] = cachedScan{s, c.run}
}

// endRun ends a refresh and forgets every scan it did not use. Each x.com
// release names its chunks anew, so without this the scans of every past
// release would stay in memory.
func (c *chunkCache) endRun() {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.scans, func(_ string, s cachedScan) bool { return s.run != c.run })
	c.run++
}

// scanAll returns the scan of every URL in order. Only URLs the cache lacks are
// downloaded, chunkWorkers at a time, and each download is tried twice. When a
// chunk still fails, scanAll returns an error and no scans, so a refresh never
// applies part of the chunk set; the chunks that did download stay cached.
func (c *chunkCache) scanAll(urls []string, fetch func(string) (string, error)) ([]chunkScan, error) {
	out := make([]chunkScan, len(urls))
	var missing []int
	for i, u := range urls {
		if s, ok := c.get(u); ok {
			out[i] = s
			continue
		}
		missing = append(missing, i)
	}
	errs := make([]error, len(urls))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(chunkWorkers, len(missing)) {
		wg.Go(func() {
			for i := range jobs {
				out[i], errs[i] = c.fetchChunk(urls[i], fetch)
			}
		})
	}
	for _, i := range missing {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := firstChunkError(errs); err != nil {
		return nil, err
	}
	return out, nil
}

// fetchChunk downloads and scans one chunk, trying the download twice, and
// caches the scan on success.
func (c *chunkCache) fetchChunk(url string, fetch func(string) (string, error)) (chunkScan, error) {
	js, err := fetch(url)
	if err != nil {
		js, err = fetch(url)
	}
	if err != nil {
		return chunkScan{}, fmt.Errorf("queryids: fetch chunk %s: %w", url, err)
	}
	s := scanChunk(js)
	c.put(url, s)
	return s, nil
}

// firstChunkError reports the first failed chunk and how many failed in all.
func firstChunkError(errs []error) error {
	var first error
	n := 0
	for _, err := range errs {
		if err == nil {
			continue
		}
		if first == nil {
			first = err
		}
		n++
	}
	if first == nil {
		return nil
	}
	return fmt.Errorf("%d chunk(s) failed, first: %w", n, first)
}

// mergeChunkScans joins the chunk scans. An op whose chunks all give one queryId
// takes it. An op given different queryIds by different chunks is left out and
// logged, because nothing tells which one the web client sends for it. Feature
// lists keep the first chunk's list.
func mergeChunkScans(scans []chunkScan) (map[string]string, map[string][]string) {
	ids := map[string]string{}
	seen := map[string][]string{}
	feats := map[string][]string{}
	for _, s := range scans {
		for op, qid := range s.ids {
			if !slices.Contains(seen[op], qid) {
				seen[op] = append(seen[op], qid)
			}
			ids[op] = qid
		}
		for op, f := range s.feats {
			if _, ok := feats[op]; !ok {
				feats[op] = f
			}
		}
	}
	for _, op := range slices.Sorted(maps.Keys(seen)) {
		if len(seen[op]) > 1 {
			logging.Warnf(context.Background(), "queryids: %s has differing queryIds in chunks %v; keeping its current one", op, seen[op])
			delete(ids, op)
		}
	}
	return ids, feats
}

// combineManifest lays the main and api bundle results over the chunk results:
// where both declare an op, the main bundle's queryId and flag list win.
func combineManifest(ids map[string]string, feats map[string][]string, scans []chunkScan) (map[string]string, map[string][]string) {
	outIDs, outFeats := mergeChunkScans(scans)
	maps.Copy(outIDs, ids)
	maps.Copy(outFeats, feats)
	return outIDs, outFeats
}
