package xapi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
)

// mediaHeadSize is how much of a file DetectMediaType reads. It holds the longest
// signature, the brand list of an MP4.
const mediaHeadSize = 512

// mediaSignatures tell the media types an upload may have by the first bytes of
// the file; size is the size of the whole file. They are the types x.com took in
// a live test. It refused every TIFF ("media type unrecognized") and WebM ("media
// processing failed"), so those are left out.
var mediaSignatures = []struct {
	mediaType string
	match     func(head []byte, size int64) bool
}{
	{"image/jpeg", startsWith("\xff\xd8\xff")},
	{"image/png", startsWith("\x89PNG\r\n\x1a\n")},
	{"image/gif", startsWith("GIF87a", "GIF89a")},
	{"image/webp", isWebP},
	{"image/bmp", isBMP},
	{"video/mp4", isMP4},
	{"video/quicktime", isQuickTime},
}

// DetectMediaType returns the media type of a file of size bytes by its content
// and rewinds the file. What the sender calls the file is not asked, because
// many clients name no type or application/octet-stream. A file of another kind,
// an empty one included, is ErrBadInput.
func DetectMediaType(file io.ReadSeeker, size int64) (string, error) {
	head := make([]byte, min(size, mediaHeadSize))
	if _, err := io.ReadFull(file, head); err != nil {
		return "", fmt.Errorf("read media: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind media: %w", err)
	}
	for _, s := range mediaSignatures {
		if s.match(head, size) {
			return s.mediaType, nil
		}
	}
	return "", fmt.Errorf("%w: the content of the file is not JPEG, PNG, GIF, WebP, BMP, MP4 or MOV", ErrBadInput)
}

func startsWith(signatures ...string) func([]byte, int64) bool {
	return func(head []byte, _ int64) bool {
		return slices.ContainsFunc(signatures, func(s string) bool { return bytes.HasPrefix(head, []byte(s)) })
	}
}

// isWebP looks past RIFF, which AVI and WAV files start with too.
func isWebP(head []byte, _ int64) bool {
	return len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP"
}

// isBMP also checks the reserved bytes and the size of the second header (40 to
// 124 bytes, or 12 for the oldest form), because a text can start with "BM".
func isBMP(head []byte, _ int64) bool {
	if len(head) < 18 || string(head[:2]) != "BM" || binary.LittleEndian.Uint32(head[6:]) != 0 {
		return false
	}
	n := binary.LittleEndian.Uint32(head[14:])
	return n == 12 || (n >= 40 && n <= 124)
}

// firstBox returns the type and content of the first box of an ISO media file
// (MP4, MOV), as far as head holds it, or "" when head does not start with a box
// that fits in the file. The size check keeps texts out: four printable
// characters read as a size of over 512 MiB.
func firstBox(head []byte, size int64) (string, []byte) {
	if len(head) < 8 {
		return "", nil
	}
	n := int64(binary.BigEndian.Uint32(head))
	if n == 1 { // the real size is in the 8 bytes after the type
		return string(head[4:8]), nil
	}
	if n < 8 || n > size {
		return "", nil
	}
	return string(head[4:8]), head[8:min(n, int64(len(head)))]
}

// boxBrands returns the brands of a file that starts with an ftyp box: its own
// one first, then the ones it is compatible with.
func boxBrands(head []byte, size int64) []string {
	kind, box := firstBox(head, size)
	if kind != "ftyp" || len(box) < 8 {
		return nil
	}
	brands := []string{string(box[:4])}
	for b := range slices.Chunk(box[8:], 4) {
		brands = append(brands, string(b))
	}
	return brands
}

// notVideoBrands are the ftyp brands of photo files (HEIC, AVIF, Canon raw) and
// audio files. Those files share the box structure of MP4 and often name an MP4
// brand as compatible.
var notVideoBrands = []string{
	"heic", "heix", "heim", "heis", "hevc", "hevx", "hevm", "hevs", "mif1", "mif2", "msf1", "avif", "avis", "crx ",
	"M4A ", "M4B ", "M4P ",
}

func isMP4(head []byte, size int64) bool {
	brands := boxBrands(head, size)
	if len(brands) == 0 || slices.Contains(notVideoBrands, brands[0]) {
		return false
	}
	return slices.ContainsFunc(brands, func(b string) bool {
		return strings.HasPrefix(b, "iso") || strings.HasPrefix(b, "mp4") || b == "avc1" || b == "M4V "
	})
}

// isQuickTime also takes a MOV without an ftyp box, which older cameras and
// editors write: it starts with one of the other top-level boxes.
func isQuickTime(head []byte, size int64) bool {
	if brands := boxBrands(head, size); len(brands) > 0 {
		return brands[0] == "qt  "
	}
	kind, _ := firstBox(head, size)
	return slices.Contains([]string{"moov", "mdat", "wide", "free", "skip", "pnot"}, kind)
}
