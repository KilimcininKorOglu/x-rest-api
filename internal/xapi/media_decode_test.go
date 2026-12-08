package xapi

import (
	"strings"
	"testing"
)

// TestDecodeUploadReadsJSON checks an INIT/FINALIZE style reply is decoded.
func TestDecodeUploadReadsJSON(t *testing.T) {
	out, err := decodeUpload("MediaInit", []byte(`{"media_id_string":"710"}`))
	if err != nil || out["media_id_string"] != "710" {
		t.Errorf("decodeUpload = %v, %v; want media_id_string 710", out, err)
	}
}

// TestDecodeUploadEmptyBodyIsNoData checks APPEND's empty 204 body is no data
// and no error.
func TestDecodeUploadEmptyBodyIsNoData(t *testing.T) {
	out, err := decodeUpload("MediaAppend", nil)
	if err != nil || out != nil {
		t.Errorf("decodeUpload = %v, %v; want nil, nil", out, err)
	}
}

// TestDecodeUploadRefusesNonJSON checks a 2xx body that is not JSON, such as an
// HTML page, is an error instead of a silent empty result.
func TestDecodeUploadRefusesNonJSON(t *testing.T) {
	out, err := decodeUpload("MediaInit", []byte("<html>maintenance</html>"))
	if err == nil || out != nil || !strings.Contains(err.Error(), "MediaInit: decode") {
		t.Errorf("decodeUpload = %v, %v; want a named decode error", out, err)
	}
}
