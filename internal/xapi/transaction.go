package xapi

// Runtime generator for the x-client-transaction-id header. x.com
// enforces this header only on hardened ops (search here). It is derived from the
// home page's twitter-site-verification key plus the loading-x-anim SVG frames,
// so it needs no headless browser. The animation key is built on first use and
// rebuilt when x.com refuses an id made from it (404); the id is keyed to each
// request's method+path.

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

const (
	defaultKeyword       = "obfiowerehiring"
	additionalRandom     = 3
	onDemandFileURL      = "https://abs.twimg.com/responsive-web/client-web/ondemand.s.%sa.js"
	txEpochOffsetSeconds = 1682924400
	txTotalTime          = 4096
)

var (
	onDemandFileRe = regexp.MustCompile(`,(\d+):["']ondemand\.s["']`)
	indicesRe      = regexp.MustCompile(`\(\w\[(\d{1,2})\],\s*16\)`)
	digitsRe       = regexp.MustCompile(`[^\d]+`)
)

// txRetryAfter is how long a failed first build is reused before x.com is asked
// again, and the least time between two builds once a key exists. Without a
// wait every request would refetch the home page while x.com keeps failing;
// without a retry one failure would last until a restart.
const txRetryAfter = time.Minute

// txKey is one built animation key. It never changes once built; a rebuild makes
// a new txKey and swaps it in, so an id is always made from one whole key.
type txKey struct {
	keyBytes       []byte
	animationKey   string
	rowIndex       int
	keyByteIndices []int
}

// txGen builds and caches the animation key, then generates per-request ids.
type txGen struct {
	home  func() (string, error)       // loads the x.com home page
	asset func(string) (string, error) // loads a client asset (the ondemand chunk)
	now   func() time.Time

	mu         sync.Mutex
	key        *txKey        // nil until the first build succeeds
	gen        int           // counts successful builds; an id carries the gen of its key
	lastErr    error         // the last first-build failure, returned until retryAt
	retryAt    time.Time     // when a failed first build may run again
	builtAt    time.Time     // when the last build started that a key came from or a rebuild tried
	rebuilding chan struct{} // closed when the running rebuild ends; nil when none runs
}

func newTxGen(home func() (string, error), asset func(string) (string, error)) *txGen {
	return &txGen{home: home, asset: asset, now: time.Now}
}

// TransactionID returns the header value for method+path and the gen of the key
// that made it, building the animation key on first use. An empty method
// defaults to GET.
func (g *txGen) TransactionID(method, path string) (string, int, error) {
	k, gen, err := g.ensure()
	if err != nil {
		return "", 0, err
	}
	if method == "" {
		method = "GET"
	}
	return k.generate(method, path), gen, nil
}

// ensure returns the current key, building it unless it is built already. A
// failed build is returned without a new attempt until txRetryAfter has passed.
// A failure that sent no request (no account to load the home page yet) starts
// no wait, so the first account added is used at once.
func (g *txGen) ensure() (*txKey, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.key != nil {
		return g.key, g.gen, nil
	}
	if g.lastErr != nil && g.now().Before(g.retryAt) {
		return nil, 0, g.lastErr
	}
	started := g.now()
	k, err := g.build()
	if err == nil {
		g.key, g.lastErr, g.builtAt = k, nil, started
		g.gen++
		return g.key, g.gen, nil
	}
	g.lastErr = err
	if !errors.Is(err, errNoHomeAccount) {
		g.retryAt = g.now().Add(txRetryAfter)
		log.Printf("tx: key build failed, next attempt after %s: %v", g.retryAt.Format(time.RFC3339), err)
	}
	return nil, 0, err
}

// Rebuild replaces the key whose id x.com refused, and reports whether a newer
// key than gen is now in use. When another caller already rebuilt it, nothing
// is built; a caller that arrives while a rebuild runs waits for that one, so
// many refusals at once cost one build. Builds run at least txRetryAfter apart,
// counted from the last start whether it worked or not, so 404s with another
// cause (a dead session, a missing resource) cost at most one home load a
// minute. The build runs outside the lock, so ids from the current key are
// still made while the home page loads. A failed rebuild keeps the current key.
func (g *txGen) Rebuild(gen int) bool {
	start, wait, newer := g.claimRebuild(gen)
	if wait != nil {
		<-wait
		return g.newerThan(gen)
	}
	if !start {
		return newer
	}
	k, err := g.build()
	return g.finishRebuild(k, err)
}

// claimRebuild decides under the lock what a refusal of key gen needs: start
// reports that this caller builds, wait is a running rebuild to wait for, and
// newer reports that a newer key is in use already.
func (g *txGen) claimRebuild(gen int) (start bool, wait chan struct{}, newer bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.key == nil:
		return false, nil, false
	case gen != g.gen:
		return false, nil, true
	case g.rebuilding != nil:
		return false, g.rebuilding, false
	case g.now().Before(g.builtAt.Add(txRetryAfter)):
		return false, nil, false
	}
	g.builtAt = g.now()
	g.rebuilding = make(chan struct{})
	return true, nil, false
}

// finishRebuild swaps in a newly built key, wakes the callers that waited for
// it, and reports whether a newer key is now in use.
func (g *txGen) finishRebuild(k *txKey, err error) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	close(g.rebuilding)
	g.rebuilding = nil
	if err != nil {
		log.Printf("tx: key rebuild after a refused id failed, keeping the old key: %v", err)
		return false
	}
	g.key = k
	g.gen++
	return true
}

// newerThan reports whether a newer key than gen is in use.
func (g *txGen) newerThan(gen int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gen != gen
}

// build fetches the home page and ondemand.s file and derives a new animation key.
func (g *txGen) build() (*txKey, error) {
	home, err := g.home()
	if err != nil {
		return nil, fmt.Errorf("tx: fetch home: %w", err)
	}
	doc, err := html.Parse(strings.NewReader(home))
	if err != nil {
		return nil, fmt.Errorf("tx: parse home: %w", err)
	}
	verification := metaContent(doc, "twitter-site-verification")
	if verification == "" {
		return nil, fmt.Errorf("tx: twitter-site-verification key not found")
	}
	k := &txKey{}
	if k.keyBytes, err = base64.StdEncoding.DecodeString(verification); err != nil {
		return nil, fmt.Errorf("tx: decode key: %w", err)
	}
	ondemand, err := g.fetchOndemand(home)
	if err != nil {
		return nil, err
	}
	if k.rowIndex, k.keyByteIndices, err = parseIndices(ondemand); err != nil {
		return nil, err
	}
	row, err := frameRow(doc, k.keyBytes, k.rowIndex)
	if err != nil {
		return nil, err
	}
	k.animationKey = k.animate(row)
	return k, nil
}

// fetchOndemand resolves the ondemand.s file URL from the home HTML and fetches it.
func (g *txGen) fetchOndemand(home string) (string, error) {
	m := onDemandFileRe.FindStringSubmatch(home)
	if m == nil {
		return "", fmt.Errorf("tx: ondemand.s index not found")
	}
	// The chunk hash is not always hex, so accept the URL-safe set. Exactly one
	// entry may carry the index: with two, the wrong chunk could be loaded.
	hashRe := regexp.MustCompile(`,` + m[1] + `:"([a-zA-Z0-9_-]+)"`)
	hm := hashRe.FindAllStringSubmatch(home, -1)
	if len(hm) != 1 {
		return "", fmt.Errorf("tx: want one ondemand.s hash for chunk %s, found %d", m[1], len(hm))
	}
	return g.asset(fmt.Sprintf(onDemandFileURL, hm[0][1]))
}

// parseIndices extracts the row index and key-byte indices from the ondemand file.
func parseIndices(ondemand string) (int, []int, error) {
	matches := indicesRe.FindAllStringSubmatch(ondemand, -1)
	if len(matches) < 2 {
		return 0, nil, fmt.Errorf("tx: could not get KEY_BYTE indices")
	}
	nums := make([]int, 0, len(matches))
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, nil, fmt.Errorf("tx: KEY_BYTE index %q: %w", m[1], err)
		}
		nums = append(nums, n)
	}
	return nums[0], nums[1:], nil
}

// generate builds the transaction id for one request.
func (g *txKey) generate(method, path string) string {
	timeNow := int((time.Now().UnixMilli() - txEpochOffsetSeconds*1000) / 1000)
	timeBytes := []byte{
		byte(timeNow & 0xFF), byte((timeNow >> 8) & 0xFF),
		byte((timeNow >> 16) & 0xFF), byte((timeNow >> 24) & 0xFF),
	}
	payload := fmt.Sprintf("%s!%s!%d%s%s", method, path, timeNow, defaultKeyword, g.animationKey)
	sum := sha256.Sum256([]byte(payload))

	buf := make([]byte, 0, len(g.keyBytes)+4+16+1)
	buf = append(buf, g.keyBytes...)
	buf = append(buf, timeBytes...)
	buf = append(buf, sum[:16]...)
	buf = append(buf, additionalRandom)

	// Non-security XOR mask mirroring x.com's client JS (Math.random); the value
	// 0-255 fits a byte exactly, so neither the weak RNG nor the conversion is a risk.
	randNum := byte(rand.Intn(256)) // #nosec G404 G115
	out := make([]byte, 0, len(buf)+1)
	out = append(out, randNum)
	for _, b := range buf {
		out = append(out, b^randNum)
	}
	return strings.TrimRight(base64.StdEncoding.EncodeToString(out), "=")
}

// animate turns one frame row and the derived target time into the animation key.
func (g *txKey) animate(frames []int) string {
	fromColor := []float64{float64(frames[0]), float64(frames[1]), float64(frames[2]), 1.0}
	toColor := []float64{float64(frames[3]), float64(frames[4]), float64(frames[5]), 1.0}
	fromRotation := []float64{0.0}
	toRotation := []float64{solve(float64(frames[6]), 60.0, 360.0, true)}

	rest := frames[7:]
	curves := make([]float64, len(rest))
	for i, item := range rest {
		curves[i] = solve(float64(item), isOdd(i), 1.0, false)
	}

	frameTime := 1
	for _, idx := range g.keyByteIndices {
		frameTime *= int(g.keyBytes[idx]) % 16
	}
	frameTime = int(math.Round(float64(frameTime)/10)) * 10
	targetTime := float64(frameTime) / txTotalTime

	val := newCubic(curves).value(targetTime)
	color := clampColor(interpolate(fromColor, toColor, val))
	rotation := interpolate(fromRotation, toRotation, val)
	matrix := rotationMatrix(rotation[0])

	var sb strings.Builder
	for i := 0; i < len(color)-1; i++ {
		fmt.Fprintf(&sb, "%x", int(math.RoundToEven(color[i])))
	}
	for _, v := range matrix {
		rounded := roundEven2(v)
		if rounded < 0 {
			rounded = -rounded
		}
		hexVal := floatToHex(rounded)
		switch {
		case strings.HasPrefix(hexVal, "."):
			sb.WriteString(strings.ToLower("0" + hexVal))
		case hexVal != "":
			sb.WriteString(hexVal)
		default:
			sb.WriteString("0")
		}
	}
	sb.WriteString("00")
	return strings.NewReplacer(".", "", "-", "").Replace(sb.String())
}

// solve maps a byte value into [min,max], flooring or rounding to 2 decimals.
func solve(value, minVal, maxVal float64, rounding bool) float64 {
	result := value*(maxVal-minVal)/255 + minVal
	if rounding {
		return math.Floor(result)
	}
	return roundEven2(result)
}

func isOdd(n int) float64 {
	if n%2 != 0 {
		return -1.0
	}
	return 0.0
}

// roundEven2 rounds to 2 decimals with banker's rounding, matching Python round().
func roundEven2(x float64) float64 {
	return math.RoundToEven(x*100) / 100
}

func clampColor(in []float64) []float64 {
	out := make([]float64, len(in))
	for i, v := range in {
		out[i] = math.Max(0, math.Min(255, v))
	}
	return out
}
