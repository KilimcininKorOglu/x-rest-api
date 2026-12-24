package xapi

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// pad is the rest of a file after its header, so a box of the header fits.
var pad = strings.Repeat("\x00", 600)

// mediaFiles are the starts of files of each accepted type. The headers come
// from files ffmpeg, ImageMagick and cwebp wrote, or from the format's
// specification for the older forms.
var mediaFiles = []struct{ name, want, head string }{
	{"jpeg", "image/jpeg", "\xff\xd8\xff\xe0\x00\x10JFIF\x00"},
	{"jpeg from a camera", "image/jpeg", "\xff\xd8\xff\xe1\x00\x10Exif\x00"},
	{"png", "image/png", "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"},
	{"gif 87a", "image/gif", "GIF87a\x40\x00\x40\x00"},
	{"gif 89a", "image/gif", "GIF89a\x40\x00\x40\x00"},
	{"webp", "image/webp", "RIFF\x1e\x02\x00\x00WEBPVP8 "},
	{"bmp", "image/bmp", "BM\x36\x30\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00\x40\x00"},
	{"bmp v5", "image/bmp", "BM\x36\x30\x00\x00\x00\x00\x00\x00\x8a\x00\x00\x00\x7c\x00\x00\x00\x40\x00"},
	{"mp4", "video/mp4", "\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41"},
	{"mp4 in fragments", "video/mp4", "\x00\x00\x00\x1cftypiso5\x00\x00\x02\x00iso5iso6mp41"},
	{"m4v", "video/mp4", "\x00\x00\x00\x20ftypM4V \x00\x00\x02\x00M4V isomiso2avc1"},
	{"mp4 of a camera brand", "video/mp4", "\x00\x00\x00\x1cftypXAVC\x01\x00\x1f\xffXAVCmp42iso2"},
	{"mov", "video/quicktime", "\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00qt  "},
	{"old mov, index first", "video/quicktime", "\x00\x00\x00\x6cmoov\x00\x00\x00\x64mvhd"},
	{"old mov, data first", "video/quicktime", "\x00\x00\x00\x08wide\x00\x00\x00\x20mdat"},
	{"old mov over 4 GB form", "video/quicktime", "\x00\x00\x00\x01mdat\x00\x00\x00\x00\x00\x00\x01\x00"},
}

// otherFiles are files that must be refused: many start as an accepted type does,
// and x.com refused TIFF and WebM in a live test.
var otherFiles = map[string]string{
	"empty":             "",
	"text":              "just a text, long enough to hold every signature",
	"text with BM":      "BMW is a car maker, and this is a text about it",
	"text with a box":   "the free text looks like a box of a MOV file",
	"html":              "<!DOCTYPE html><html><script>alert(1)</script></html>",
	"svg":               `<svg xmlns="http://www.w3.org/2000/svg"/>`,
	"pdf":               "%PDF-1.7\n",
	"zip":               "PK\x03\x04\x14\x00" + pad,
	"program":           "\x7fELF\x02\x01\x01" + pad,
	"avi":               "RIFF\xac\x2d\x00\x00AVI LIST" + pad,
	"wav":               "RIFF\xac\x2d\x00\x00WAVEfmt " + pad,
	"mkv":               "\x1a\x45\xdf\xa3\xa3\x42\x86\x81\x01\x42\xf7\x81\x01\x42\x82\x88matroska\x42\x87" + pad,
	"heic":              "\x00\x00\x00\x24ftypheic\x00\x00\x00\x00mif1MiPrmiafMiHBheic" + pad,
	"avif":              "\x00\x00\x00\x20ftypavif\x00\x00\x00\x00avifmif1miafMA1B" + pad,
	"moving avif":       "\x00\x00\x00\x20ftypavis\x00\x00\x00\x00avismsf1iso8mif1" + pad,
	"m4a":               "\x00\x00\x00\x1cftypM4A \x00\x00\x02\x00M4A isomiso2" + pad,
	"unknown brand":     "\x00\x00\x00\x14ftypabcd\x00\x00\x02\x00abcd" + pad,
	"zeros":             pad,
	"cut png":           "\x89PNG",
	"cut webp":          "RIFF\x1e\x02\x00\x00WE",
	"cut bmp":           "BM\x36\x30\x00\x00",
	"cut mp4":           "\x00\x00\x00\x20ftypisom",
	"cut box":           "\x00\x00\x00",
	"tiff":              "II*\x00\x08\x00\x00\x00" + pad,
	"tiff, big endian":  "MM\x00*\x00\x00\x00\x08" + pad,
	"webm":              "\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\x82\x84webm\x42\x87" + pad,
	"mp4 not at start":  " \x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41" + pad,
	"mov box too large": "\x00\xff\xff\xffmoov" + pad,
}

// TestDetectMediaTypeReadsTheContent checks each accepted type is told by the
// file's first bytes, and that the file is left at its start: x.com would get
// one without its header otherwise.
func TestDetectMediaTypeReadsTheContent(t *testing.T) {
	for _, f := range mediaFiles {
		file := bytes.NewReader([]byte(f.head + pad))
		got, err := DetectMediaType(file, file.Size())
		if err != nil || got != f.want {
			t.Errorf("%s: %q, %v; want %s", f.name, got, err, f.want)
		}
		left, err := io.ReadAll(file)
		if err != nil || string(left) != f.head+pad {
			t.Errorf("%s: %d bytes left to read (%v), want the whole file", f.name, len(left), err)
		}
	}
}

// TestDetectMediaTypeRefusesOtherFiles checks any other file is a caller's
// mistake that names the accepted types.
func TestDetectMediaTypeRefusesOtherFiles(t *testing.T) {
	for name, content := range otherFiles {
		got, err := DetectMediaType(strings.NewReader(content), int64(len(content)))
		if got != "" || !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %q, %v; want ErrBadInput", name, got, err)
			continue
		}
		for _, kind := range []string{"JPEG", "PNG", "GIF", "WebP", "BMP", "MP4", "MOV"} {
			if !strings.Contains(err.Error(), kind) {
				t.Errorf("%s: error %q does not name %s", name, err, kind)
			}
		}
	}
}
