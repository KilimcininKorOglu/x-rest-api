package xapi

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Poll voting. A poll card names its vote handler in the "api" binding
// (capi://passthrough/1); the web client sends the vote as a form POST to that
// handler on the caps host, and the reply is the updated card.

const pollVoteURL = "https://caps.x.com/v2/capi/passthrough/1"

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
		return nil, fmt.Errorf("PollVote %s: poll card has no card uri or name", tweetID)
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
		return nil, fmt.Errorf("PollVote: reply has no card: %s", responseErr(payload))
	}
	p := parsePollCard(card)
	if p.SelectedChoice != choice {
		return nil, fmt.Errorf("PollVote: x.com recorded choice %d, want %d", p.SelectedChoice, choice)
	}
	return p, nil
}
