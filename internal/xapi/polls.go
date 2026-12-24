package xapi

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Poll voting. A poll card names its vote handler in the "api" binding
// (capi://passthrough/1); the web client sends the vote as a form POST to that
// handler on the caps host, and the reply is the updated card.

const pollVoteURL = "https://caps.x.com/v2/capi/passthrough/1"

// Poll creation. The web client first posts the poll as card_data to the caps
// host, which answers with a card:// uri, and then sends that uri as card_uri in
// CreateTweet.

const pollCardCreateURL = "https://caps.x.com/v2/cards/create.json"

// The web composer's poll limits. x.com answers a choice count or a duration
// outside them with HTTP 500 (code 131), and a blank or longer choice with
// HTTP 400.
const (
	MinPollChoices     = 2
	MaxPollChoices     = 4
	MaxPollChoice      = 25 // UTF-16 code units, as the composer's input counts
	MinPollMinutes     = 5
	MaxPollMinutes     = 7 * 24 * 60
	DefaultPollMinutes = 24 * 60
)

// PollRequest is a text poll to attach to a new tweet. A zero DurationMinutes
// means DefaultPollMinutes, the composer's default of one day.
type PollRequest struct {
	Choices         []string
	DurationMinutes int
}

// checkTweetPoll refuses a poll the web composer would not send: a poll next to
// media or a quoted tweet, a choice count outside 2 to 4, a blank or too long
// choice, or a duration outside 5 minutes to 7 days. A tweet without a poll
// passes.
func checkTweetPoll(t TweetRequest) error {
	switch {
	case t.Poll == nil:
		return nil
	case len(t.MediaIDs) > 0 || t.QuoteOf != "":
		return fmt.Errorf("%w: a poll cannot go with media_ids or quote_of", ErrBadInput)
	}
	if err := checkPollShape(*t.Poll); err != nil {
		return err
	}
	for i, ch := range t.Poll.Choices {
		if err := checkPollChoice(i+1, ch); err != nil {
			return err
		}
	}
	return nil
}

// checkPollShape refuses a choice count outside 2 to 4 and a duration outside
// 5 minutes to 7 days.
func checkPollShape(p PollRequest) error {
	if len(p.Choices) < MinPollChoices || len(p.Choices) > MaxPollChoices {
		return fmt.Errorf("%w: a poll needs %d to %d choices, got %d", ErrBadInput, MinPollChoices, MaxPollChoices, len(p.Choices))
	}
	if p.DurationMinutes != 0 && (p.DurationMinutes < MinPollMinutes || p.DurationMinutes > MaxPollMinutes) {
		return fmt.Errorf("%w: poll duration_minutes must be between %d and %d, got %d", ErrBadInput, MinPollMinutes, MaxPollMinutes, p.DurationMinutes)
	}
	return nil
}

// checkPollChoice refuses a blank choice and one over MaxPollChoice UTF-16
// code units.
func checkPollChoice(n int, choice string) error {
	if strings.TrimSpace(choice) == "" {
		return fmt.Errorf("%w: poll choice %d is blank", ErrBadInput, n)
	}
	if l := len(utf16.Encode([]rune(choice))); l > MaxPollChoice {
		return fmt.Errorf("%w: poll choice %d is %d characters long, the limit is %d", ErrBadInput, n, l, MaxPollChoice)
	}
	return nil
}

// pollCardData is the card_data the web client posts for a text poll.
func pollCardData(p PollRequest) map[string]any {
	data := map[string]any{
		"twitter:card":                  fmt.Sprintf("poll%dchoice_text_only", len(p.Choices)),
		"twitter:api:api:endpoint":      "1",
		"twitter:long:duration_minutes": cmp.Or(p.DurationMinutes, DefaultPollMinutes),
	}
	for i, ch := range p.Choices {
		data[fmt.Sprintf("twitter:string:choice%d_label", i+1)] = ch
	}
	return data
}

// createPollCard creates the poll card and returns its card:// uri.
func (c *XClient) createPollCard(p PollRequest) (string, error) {
	raw, err := json.Marshal(pollCardData(p))
	if err != nil {
		return "", fmt.Errorf("CardCreate: %w", err)
	}
	payload, err := c.callForm("CardCreate", pollCardCreateURL, url.Values{"card_data": {string(raw)}})
	if err != nil {
		return "", err
	}
	uri := asString(payload["card_uri"])
	if !strings.HasPrefix(uri, "card://") {
		return "", replyErrorf("CardCreate: reply has no card uri: %s", responseErr(payload))
	}
	return uri, nil
}

// VotePoll votes for the 1-based option choice in the poll attached to a tweet
// and returns the updated poll. The tweet is read first, so a tweet without a
// poll, a finished poll, a poll the account already voted in, or a choice the
// poll does not have is refused with ErrBadInput before any vote is sent.
func (c *XClient) VotePoll(tweetID string, choice int) (*Poll, error) {
	if !isDigits(tweetID) {
		return nil, fmt.Errorf("%w: tweet id must be numeric, got %q", ErrBadInput, tweetID)
	}
	tw, err := c.GetTweetResult(tweetID)
	if err != nil {
		return nil, err
	}
	if tw == nil {
		return nil, fmt.Errorf("PollVote %s: %w", tweetID, ErrTweetNotFound)
	}
	var poll *Poll
	if tw.Card != nil {
		poll = tw.Card.Poll
	}
	form, err := pollVoteForm(tweetID, poll, choice)
	if err != nil {
		return nil, err
	}
	payload, err := c.callForm("PollVote", pollVoteURL, form)
	if err != nil {
		return nil, err
	}
	return parsePollVote(payload, choice)
}

// pollVoteForm builds the vote form for one poll, refusing every vote x.com
// would reject: no poll, a finished poll, an existing vote of this account, or
// a choice outside 1..len(options).
func pollVoteForm(tweetID string, p *Poll, choice int) (url.Values, error) {
	switch {
	case p == nil:
		return nil, fmt.Errorf("%w: tweet %s has no poll", ErrBadInput, tweetID)
	case p.Finished:
		return nil, fmt.Errorf("%w: the poll in tweet %s has ended", ErrBadInput, tweetID)
	case p.SelectedChoice != 0:
		return nil, fmt.Errorf("%w: this account already voted for option %d", ErrBadInput, p.SelectedChoice)
	case choice < 1 || choice > len(p.Options):
		return nil, fmt.Errorf("%w: choice must be between 1 and %d, got %d", ErrBadInput, len(p.Options), choice)
	case !strings.HasPrefix(p.CardURI, "card://") || p.CardName == "":
		return nil, replyErrorf("PollVote %s: poll card has no card uri or name", tweetID)
	}
	return url.Values{
		"twitter:string:card_uri":           {p.CardURI},
		"twitter:long:original_tweet_id":    {tweetID},
		"twitter:string:response_card_name": {p.CardName},
		"twitter:string:cards_platform":     {"Web-12"},
		"twitter:string:selected_choice":    {strconv.Itoa(choice)},
	}, nil
}

// parsePollVote reads the updated card from a vote reply. A 200 alone is not
// success: the card must record the choice that was sent.
func parsePollVote(payload map[string]any, choice int) (*Poll, error) {
	card := asMap(payload["card"])
	if card == nil {
		return nil, replyErrorf("PollVote: reply has no card: %s", responseErr(payload))
	}
	p := parsePollCard(card)
	if p.SelectedChoice != choice {
		return nil, replyErrorf("PollVote: x.com recorded choice %d, want %d", p.SelectedChoice, choice)
	}
	return p, nil
}
