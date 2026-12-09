package xapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// mediaMetadataURL is the REST 1.1 endpoint the web client's media editor
// posts alt text to, as a JSON body with no transaction-id.
const mediaMetadataURL = "https://api.x.com/1.1/media/metadata/create.json"

// MaxAltText is x.com's alt text limit. x.com counts UTF-16 code units, so a
// character outside the Basic Multilingual Plane, such as most emoji, counts
// as 2.
const MaxAltText = 1000

// CheckAltText refuses text that is not UTF-8, text over MaxAltText, and blank
// text: x.com answers an empty text with 200 but keeps the alt text the media
// already has, and stores a text of only white space as an alt text nobody can
// read.
func CheckAltText(text string) error {
	if !utf8.ValidString(text) {
		return fmt.Errorf("%w: alt text is not valid UTF-8", ErrBadInput)
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: alt text is empty", ErrBadInput)
	}
	if n := len(utf16.Encode([]rune(text))); n > MaxAltText {
		return fmt.Errorf("%w: alt text is %d UTF-16 code units; the limit is %d", ErrBadInput, n, MaxAltText)
	}
	return nil
}

// SetAltText sets the alt text of media uploaded by this account. A tweet that
// attaches the media later shows it. Once a tweet has attached the media,
// x.com still answers 200 but the tweet keeps the alt text it had.
func (c *XClient) SetAltText(mediaID, text string) error {
	if !isDigits(mediaID) {
		return fmt.Errorf("%w: media id must be numeric, got %q", ErrBadInput, mediaID)
	}
	if _, err := strconv.ParseInt(mediaID, 10, 64); err != nil {
		return fmt.Errorf("%w: media id %s is out of range", ErrBadInput, mediaID)
	}
	if err := CheckAltText(text); err != nil {
		return err
	}
	payload := map[string]any{"media_id": mediaID, "alt_text": map[string]string{"text": text}}
	_, err := c.callJSONRaw("MediaMetadata", mediaMetadataURL, "", "application/json", payload)
	return mediaNotFound(err)
}

// mediaNotFound turns x.com's 404 code 34, its answer for a media id the
// account has no media under, into ErrNotFound, so the caller gets 404 and the
// upstream error is not counted against the account.
func mediaNotFound(err error) error {
	var up *UpstreamError
	if errors.As(err, &up) && up.Status == http.StatusNotFound && up.Code == 34 {
		return fmt.Errorf("MediaMetadata: %w: no media with that id", ErrNotFound)
	}
	return err
}
