package xapi

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// ---- math ports ------------------------------------------------------------- //

// cubic is a cubic Bezier easing curve defined by four control values.
type cubic struct{ c []float64 }

func newCubic(c []float64) cubic { return cubic{c: c} }

// value evaluates the curve at time t, mirroring the reference get_value.
func (cu cubic) value(t float64) float64 {
	if t <= 0.0 {
		return cu.slopeBelowZero() * t
	}
	if t >= 1.0 {
		return 1.0 + cu.slopeAboveOne()*(t-1.0)
	}
	return cu.solve(t)
}

// slopeBelowZero is the gradient the curve is extrapolated with before t=0.
func (cu cubic) slopeBelowZero() float64 {
	c := cu.c
	switch {
	case c[0] > 0.0:
		return c[1] / c[0]
	case c[1] == 0.0 && c[2] > 0.0:
		return c[3] / c[2]
	}
	return 0.0
}

// slopeAboveOne is the gradient the curve is extrapolated with past t=1.
func (cu cubic) slopeAboveOne() float64 {
	c := cu.c
	switch {
	case c[2] < 1.0:
		return (c[3] - 1.0) / (c[2] - 1.0)
	case c[2] == 1.0 && c[0] < 1.0:
		return (c[1] - 1.0) / (c[0] - 1.0)
	}
	return 0.0
}

// solve binary-searches the curve parameter whose x matches t, then returns its y.
func (cu cubic) solve(t float64) float64 {
	c := cu.c
	start, end, mid := 0.0, 1.0, 0.0
	for start < end {
		mid = (start + end) / 2
		xEst := cubicCalc(c[0], c[2], mid)
		if abs(t-xEst) < 0.00001 {
			return cubicCalc(c[1], c[3], mid)
		}
		if xEst < t {
			start = mid
		} else {
			end = mid
		}
	}
	return cubicCalc(c[1], c[3], mid)
}

func cubicCalc(a, b, m float64) float64 {
	return 3.0*a*(1-m)*(1-m)*m + 3.0*b*(1-m)*m*m + m*m*m
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// interpolate blends two equal-length vectors by factor f.
func interpolate(from, to []float64, f float64) []float64 {
	out := make([]float64, len(from))
	for i := range from {
		out[i] = from[i]*(1-f) + to[i]*f
	}
	return out
}

// rotationMatrix returns [cos, -sin, sin, cos] for the given degrees.
func rotationMatrix(degrees float64) []float64 {
	rad := degrees * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	return []float64{cos, -sin, sin, cos}
}

// floatToHex ports the reference float-to-hex used for the matrix values.
func floatToHex(x float64) string {
	var result []string
	quotient := int(x)
	fraction := x - float64(quotient)

	for quotient > 0 {
		quotient = int(x / 16)
		remainder := int(x - float64(quotient)*16)
		if remainder > 9 {
			result = append([]string{string(rune(remainder + 55))}, result...) // #nosec G115 -- remainder is 0-15 (hex digit)
		} else {
			result = append([]string{strconv.Itoa(remainder)}, result...)
		}
		x = float64(quotient)
	}
	if fraction == 0 {
		return strings.Join(result, "")
	}
	result = append(result, ".")
	for fraction > 0 {
		fraction *= 16
		integer := int(fraction)
		fraction -= float64(integer)
		if integer > 9 {
			result = append(result, string(rune(integer+55))) // #nosec G115 -- integer is 0-15 (hex digit)
		} else {
			result = append(result, strconv.Itoa(integer))
		}
	}
	return strings.Join(result, "")
}

// pathRows splits an SVG path at each "C" command and reads the digit runs of
// every segment as integers. A segment without digits stays as a nil row, so
// the row index keeps its position. A digit run too large for an int is an
// error, because a wrong number would build a wrong animation key.
func pathRows(path string) ([][]int, error) {
	var rows [][]int
	for seg := range strings.SplitSeq(path, "C") {
		var row []int
		for tok := range strings.FieldsSeq(digitsRe.ReplaceAllString(seg, " ")) {
			n, err := strconv.Atoi(tok)
			if err != nil {
				return nil, fmt.Errorf("tx: animation path number %.20q: %w", tok, err)
			}
			row = append(row, n)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// ---- HTML traversal --------------------------------------------------------- //

// metaContent returns the content attribute of <meta name="wantName">.
func metaContent(doc *html.Node, wantName string) string {
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "meta" {
			if attr(n, "name") == wantName {
				found = attr(n, "content")
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

// attr returns the value of the named attribute, or "".
func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// elementChildren returns the element (non-text) children of n.
func elementChildren(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

// animFrames returns the loading-x-anim elements in document order.
func animFrames(doc *html.Node) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && strings.HasPrefix(attr(n, "id"), "loading-x-anim") {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// frameRow selects the animation frame row keyed by the verification bytes and
// parses its SVG path into integer groups.
func frameRow(doc *html.Node, keyBytes []byte, rowIdx int) ([]int, error) {
	frames := animFrames(doc)
	if len(frames) < 4 {
		return nil, fmt.Errorf("tx: fewer than 4 loading-x-anim frames")
	}
	frame := frames[int(keyBytes[5])%4]
	svgKids := elementChildren(frame)
	if len(svgKids) == 0 {
		return nil, fmt.Errorf("tx: empty animation frame")
	}
	pathKids := elementChildren(svgKids[0])
	if len(pathKids) < 2 {
		return nil, fmt.Errorf("tx: animation frame missing path")
	}
	d := attr(pathKids[1], "d")
	if len(d) < 9 {
		return nil, fmt.Errorf("tx: animation path too short")
	}

	arr, err := pathRows(d[9:])
	if err != nil {
		return nil, err
	}

	rowValue := int(keyBytes[rowIdx]) % 16
	if rowValue >= len(arr) {
		return nil, fmt.Errorf("tx: row index %d out of range %d", rowValue, len(arr))
	}
	return arr[rowValue], nil
}
