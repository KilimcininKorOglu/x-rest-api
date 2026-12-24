package xapi

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Community Notes writes. x.com refuses a write the account may not make with a
// BirdwatchError result; the web client's note form names the error codes
// NoVerifiedPhoneNumber, NonUniquePhoneNumber and NonEligiblePhoneNumber.

// ErrNoteRefused means x.com refused a Community Notes write the account may not
// make: the reply's result has type BirdwatchError. The server answers 403 and
// leaves the account enabled and unlocked, because the cookie works.
var ErrNoteRefused = errors.New("community notes refused the write")

// Note classifications, and the tags each one takes (from the x.com web client's
// note form).
const (
	NoteMisleading    = "MisinformedOrPotentiallyMisleading"
	NoteNotMisleading = "NotMisleading"
)

var (
	misleadingTags    = []string{"FactualError", "OutdatedInformation", "MissingImportantContext", "DisputedClaimAsFact", "MisinterpretedSatire", "Other"}
	notMisleadingTags = []string{"FactuallyCorrect", "OutdatedNowButNotWhenWritten", "ClearlySatire", "PersonalOpinion", "Other"}
	helpfulTags       = []string{"Informative", "Clear", "Empathetic", "GoodSources", "UniqueContext", "AddressesClaim", "ImportantContext", "UnbiasedLanguage", "Other"}
	notHelpfulTags    = []string{"NoSources", "Incorrect", "Outdated", "Biased", "MissingKeyPoints", "Unclear", "Rude", "OffTopic", "TwitterViolationAny", "IrrelevantSources", "OpinionSpeculation", "NoteNotNeeded", "Other"}
	helpfulnessLevels = []string{"Helpful", "SomewhatHelpful", "NotHelpful"}
)

// NoteInput is a new Community Note. Tags are the reasons for the
// classification: misleading tags for MisinformedOrPotentiallyMisleading,
// not-misleading tags for NotMisleading.
type NoteInput struct {
	TweetID            string   `json:"tweet_id"`
	Classification     string   `json:"classification"`
	Tags               []string `json:"tags"`
	Text               string   `json:"text"`
	TrustworthySources bool     `json:"trustworthy_sources"`
	IsMediaNote        bool     `json:"is_media_note"`
}

// Validate reports the first field x.com's note form would not send, wrapped in
// ErrBadInput. It does not check the tweet id; the caller does.
func (in NoteInput) Validate() error {
	tags, ok := map[string][]string{NoteMisleading: misleadingTags, NoteNotMisleading: notMisleadingTags}[in.Classification]
	switch {
	case !ok:
		return fmt.Errorf("%w: classification must be %s or %s", ErrBadInput, NoteMisleading, NoteNotMisleading)
	case strings.TrimSpace(in.Text) == "":
		return fmt.Errorf("%w: provide text", ErrBadInput)
	case noteTextLength(in.Text) > noteTextMax:
		return fmt.Errorf("%w: text is longer than %d characters (a link counts as one)", ErrBadInput, noteTextMax)
	case len(in.Tags) == 0:
		return fmt.Errorf("%w: provide at least one tag from %v", ErrBadInput, tags)
	}
	return checkTags("tags", in.Tags, tags)
}

// noteTextMax is the length limit x.com's note form puts on a note's text.
const noteTextMax = 280

// noteTextLength is a lower bound of the length x.com's note form gives text.
// The form counts one per code point of the NFC form and one per link. Here a
// word holding a dot counts as one, since the form takes a bare domain for a
// link, so the bound never passes the form's count and a note the form accepts
// is never refused.
func noteTextLength(text string) int {
	text = norm.NFC.String(text)
	n := utf8.RuneCountInString(text)
	for w := range strings.FieldsSeq(text) {
		if strings.Contains(w, ".") {
			n -= utf8.RuneCountInString(w) - 1
		}
	}
	return n
}

// RatingInput rates a Community Note: a helpfulness level and the reasons for
// it, helpful and not-helpful tags in separate lists.
type RatingInput struct {
	TweetID        string   `json:"tweet_id"`
	Helpfulness    string   `json:"helpfulness"`
	HelpfulTags    []string `json:"helpful_tags"`
	NotHelpfulTags []string `json:"not_helpful_tags"`
}

// Validate reports the first field x.com's rating form would not send, wrapped
// in ErrBadInput. It does not check the tweet id; the caller does.
func (in RatingInput) Validate() error {
	if !slices.Contains(helpfulnessLevels, in.Helpfulness) {
		return fmt.Errorf("%w: helpfulness must be Helpful, SomewhatHelpful or NotHelpful", ErrBadInput)
	}
	if err := checkTags("helpful_tags", in.HelpfulTags, helpfulTags); err != nil {
		return err
	}
	return checkTags("not_helpful_tags", in.NotHelpfulTags, notHelpfulTags)
}

// checkTags reports the first tag that is not in allowed.
func checkTags(field string, tags, allowed []string) error {
	for _, t := range tags {
		if !slices.Contains(allowed, t) {
			return fmt.Errorf("%w: %s: %q is not one of %v", ErrBadInput, field, t, allowed)
		}
	}
	return nil
}

// CreateCommunityNote writes a Community Note on a tweet and returns x.com's
// result.
func (c *XClient) CreateCommunityNote(in NoteInput) (map[string]any, error) {
	misleading, notMisleading := []string{}, []string{}
	if in.Classification == NoteMisleading {
		misleading = append(misleading, in.Tags...)
	} else {
		notMisleading = append(notMisleading, in.Tags...)
	}
	data := map[string]any{
		"classification":      in.Classification,
		"misleading_tags":     misleading,
		"not_misleading_tags": notMisleading,
		"trustworthy_sources": in.TrustworthySources,
		"summary":             in.Text,
	}
	return c.noteObject("BirdwatchCreateNote", "birdwatchnote_create_v2",
		map[string]any{"tweet_id": in.TweetID, "is_media_note": in.IsMediaNote, "data_v1": data})
}

// RateCommunityNote rates a Community Note and returns x.com's result.
func (c *XClient) RateCommunityNote(noteID string, in RatingInput) (map[string]any, error) {
	data := map[string]any{
		"helpfulness_level": in.Helpfulness,
		"helpful_tags":      append([]string{}, in.HelpfulTags...),
		"not_helpful_tags":  append([]string{}, in.NotHelpfulTags...),
	}
	return c.noteObject("BirdwatchCreateRating", "birdwatchnote_rate_v3",
		map[string]any{"note_id": noteID, "tweet_id": in.TweetID, "data_v2": data})
}

// DeleteCommunityNote deletes a Community Note the account wrote. The web client
// reads no value from the reply, so any result but a refusal counts as done.
func (c *XClient) DeleteCommunityNote(noteID string) error {
	_, err := c.noteResult("BirdwatchDeleteNote", "birdwatchnote_delete", map[string]any{"note_id": noteID})
	return err
}

// DeleteCommunityNoteRating deletes the account's rating of a Community Note.
// The web client takes only the result "Done" as a deleted rating.
func (c *XClient) DeleteCommunityNoteRating(noteID string) error {
	const op = "BirdwatchDeleteRating"
	res, err := c.noteResult(op, "birdwatchnote_rating_delete", map[string]any{"note_id": noteID})
	if err == nil && res != "Done" {
		err = replyErrorf("%s: result %v, want Done", op, res)
	}
	return err
}

// noteObject is noteResult for a create or rate op, whose result is an object.
func (c *XClient) noteObject(op, field string, vars map[string]any) (map[string]any, error) {
	res, err := c.noteResult(op, field, vars)
	if err != nil {
		return nil, err
	}
	m := asMap(res)
	if m == nil {
		return nil, replyErrorf("%s: result %v, want an object", op, res)
	}
	return m, nil
}

// noteResult runs a Community Notes write and returns the value of its result
// field. A reply without that field, or with null in it, is an error, so the
// caller never reports a write x.com did not confirm. A result of type
// BirdwatchError is ErrNoteRefused with x.com's error code and reason: x.com
// sends it with HTTP 200 and no errors list, so mutate takes it as data.
func (c *XClient) noteResult(op, field string, vars map[string]any) (any, error) {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return nil, err
	}
	res := dig(payload, "data", field)
	if res == nil {
		return nil, replyErrorf("%s: no %s in the reply", op, field)
	}
	if m := asMap(res); asString(m["type"]) == "BirdwatchError" {
		return nil, noteRefusal(op, m)
	}
	return res, nil
}

// noteRefusal wraps ErrNoteRefused with the error code and reason of a
// BirdwatchError result.
func noteRefusal(op string, res map[string]any) error {
	detail := asString(res["reason"])
	if code, ok := res["error_code"]; ok {
		detail = strings.TrimSpace(fmt.Sprintf("%v %s", code, detail))
	}
	return fmt.Errorf("%s: %w: %s", op, ErrNoteRefused, detail)
}
