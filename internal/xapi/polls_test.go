package xapi

import (
	"bytes"
	"errors"
	"log"
	"net/url"
	"strings"
	"testing"
)

// captureLog redirects the standard logger into a buffer for one test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// malformedPollBindings has one valid count beside counts and a vote that are
// present but are not numbers: letters, an int overflow, a newline and an
// oversized value.
const malformedPollBindings = `{
  "choice1_label": {"string_value": "Red"}, "choice1_count": {"string_value": "12x"},
  "choice2_label": {"string_value": "Green"}, "choice2_count": {"string_value": "3"},
  "choice3_label": {"string_value": "Blue"}, "choice3_count": {"string_value": "99999999999999999999"},
  "choice4_label": {"string_value": "Gray"}, "choice4_count": {"type": "STRING"},
  "selected_choice": {"string_value": "2\nforged log line"}
}`

// TestParsePollLogsMalformedNumbers checks a count or vote that is present but
// not a number is read as 0 and logged once with its key, quoted and bounded,
// while the valid count beside it still parses.
func TestParsePollLogsMalformedNumbers(t *testing.T) {
	buf := captureLog(t)
	p := parsePoll(decode(t, malformedPollBindings))
	if len(p.Options) != 4 {
		t.Fatalf("options = %+v, want 4", p.Options)
	}
	checkFields(t, []fieldCheck{
		{"Options[0].Votes", p.Options[0].Votes, 0},
		{"Options[1].Votes", p.Options[1].Votes, 3},
		{"Options[2].Votes", p.Options[2].Votes, 0},
		{"Options[3].Votes", p.Options[3].Votes, 0},
		{"SelectedChoice", p.SelectedChoice, 0},
	})
	out := buf.String()
	if lines := strings.Count(out, "\n"); lines != 4 {
		t.Errorf("log has %d lines, want one per malformed binding (4):\n%s", lines, out)
	}
	for _, want := range []string{`choice1_count is not a number: "12x"`, "choice3_count", "choice4_count", `selected_choice is not a number: "2\nforged log line"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

// TestParsePollLogsOversizedValueBounded checks a huge non-numeric count is
// logged cut short, so a hostile card cannot flood the log.
func TestParsePollLogsOversizedValueBounded(t *testing.T) {
	buf := captureLog(t)
	huge := strings.Repeat("a", 5000)
	parsePoll(map[string]any{
		"choice1_label": map[string]any{"string_value": "Red"},
		"choice1_count": map[string]any{"string_value": huge},
	})
	if out := buf.String(); !strings.Contains(out, "choice1_count") || len(out) > 200 {
		t.Errorf("log of %d bytes, want a bounded line naming choice1_count", len(out))
	}
}

// TestParsePollAbsentNumbersLogNothing checks a poll without count bindings or
// a vote, and a poll with valid ones, parse without a log line.
func TestParsePollAbsentNumbersLogNothing(t *testing.T) {
	buf := captureLog(t)
	p := parsePoll(decode(t, `{"choice1_label": {"string_value": "Red"}, "choice2_label": {"string_value": "Green"}}`))
	if len(p.Options) != 2 || p.Options[0].Votes != 0 || p.SelectedChoice != 0 {
		t.Errorf("poll = %+v, want two options with no votes and no vote of its own", p)
	}
	parsePollCard(decode(t, graphQLPollCard))
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing for absent or valid numbers", buf.String())
	}
}

// graphQLPollCard has the shape of a captured TweetResultByRestId poll card
// (rest_id and legacy.url carry card://<id>, legacy.name is the card name),
// with synthetic labels and ids. An account that has not voted gets no
// selected_choice binding.
const graphQLPollCard = `{
  "rest_id": "card://1001",
  "legacy": {
    "name": "poll3choice_text_only",
    "url": "card://1001",
    "binding_values": [
      {"key": "choice1_label", "value": {"string_value": "Red", "type": "STRING"}},
      {"key": "choice2_label", "value": {"string_value": "Green", "type": "STRING"}},
      {"key": "choice3_label", "value": {"string_value": "Blue", "type": "STRING"}},
      {"key": "choice1_count", "value": {"string_value": "4", "type": "STRING"}},
      {"key": "choice2_count", "value": {"string_value": "0", "type": "STRING"}},
      {"key": "choice3_count", "value": {"string_value": "1", "type": "STRING"}},
      {"key": "counts_are_final", "value": {"boolean_value": false, "type": "BOOLEAN"}},
      {"key": "api", "value": {"string_value": "capi://passthrough/1", "type": "STRING"}}
    ]
  }
}`

// restPollVoteReply has the shape of a caps passthrough vote reply: a REST card
// whose binding_values are keyed by name and whose selected_choice is the
// 1-based number of the account's vote.
const restPollVoteReply = `{"card": {
  "name": "poll2choice_text_only",
  "url": "card://1002",
  "binding_values": {
    "choice1_label": {"type": "STRING", "string_value": "Yes"},
    "choice1_count": {"type": "STRING", "string_value": "7"},
    "choice2_label": {"type": "STRING", "string_value": "No"},
    "choice2_count": {"type": "STRING", "string_value": "3"},
    "counts_are_final": {"type": "BOOLEAN", "boolean_value": false},
    "selected_choice": {"type": "STRING", "string_value": "2"}
  }
}}`

// TestParsePollCardReadsGraphQLCard checks a tweet's poll card yields the card
// uri and name a vote must send, the options, and no vote of its own.
func TestParsePollCardReadsGraphQLCard(t *testing.T) {
	p := parsePollCard(decode(t, graphQLPollCard))
	if len(p.Options) != 3 {
		t.Fatalf("options = %+v, want 3", p.Options)
	}
	checkFields(t, []fieldCheck{
		{"CardURI", p.CardURI, "card://1001"},
		{"CardName", p.CardName, "poll3choice_text_only"},
		{"Finished", p.Finished, false},
		{"SelectedChoice", p.SelectedChoice, 0},
		{"Options[0].Label", p.Options[0].Label, "Red"},
		{"Options[0].Votes", p.Options[0].Votes, 4},
		{"Options[2].Label", p.Options[2].Label, "Blue"},
	})
}

// TestParsePollVoteReadsKeyedCard checks the vote reply's REST card (values
// keyed by name, uri under url) is read, including the recorded vote.
func TestParsePollVoteReadsKeyedCard(t *testing.T) {
	p, err := parsePollVote(decode(t, restPollVoteReply), 2)
	if err != nil {
		t.Fatalf("parsePollVote: %v", err)
	}
	if len(p.Options) != 2 {
		t.Fatalf("options = %+v, want 2", p.Options)
	}
	checkFields(t, []fieldCheck{
		{"CardURI", p.CardURI, "card://1002"},
		{"CardName", p.CardName, "poll2choice_text_only"},
		{"SelectedChoice", p.SelectedChoice, 2},
		{"Options[1].Votes", p.Options[1].Votes, 3},
	})
}

// TestParsePollVoteRefusesUnrecordedChoice checks a 200 reply is not taken as
// success unless its card records the choice that was sent.
func TestParsePollVoteRefusesUnrecordedChoice(t *testing.T) {
	if _, err := parsePollVote(decode(t, restPollVoteReply), 1); err == nil {
		t.Error("reply recording choice 2 accepted for a vote for 1")
	}
	if _, err := parsePollVote(decode(t, `{"errors": [{"message": "Bad request"}]}`), 1); err == nil {
		t.Error("reply without a card accepted")
	}
}

// openPoll is a three-option poll the account has not voted in.
func openPoll() *Poll {
	return &Poll{
		Options:  []PollOption{{Label: "Red"}, {Label: "Green"}, {Label: "Blue"}},
		CardURI:  "card://1001",
		CardName: "poll3choice_text_only",
	}
}

// TestPollVoteFormSendsCardFields checks the form carries the caps passthrough
// fields: the card uri and name, the tweet id, the web card platform, and the
// 1-based choice.
func TestPollVoteFormSendsCardFields(t *testing.T) {
	form, err := pollVoteForm("20", openPoll(), 2)
	if err != nil {
		t.Fatalf("pollVoteForm: %v", err)
	}
	want := url.Values{
		"twitter:string:card_uri":           {"card://1001"},
		"twitter:long:original_tweet_id":    {"20"},
		"twitter:string:response_card_name": {"poll3choice_text_only"},
		"twitter:string:cards_platform":     {"Web-12"},
		"twitter:string:selected_choice":    {"2"},
	}
	if got := form.Encode(); got != want.Encode() {
		t.Errorf("form = %s, want %s", got, want.Encode())
	}
}

// TestPollVoteFormRefusesBadVotes checks every vote x.com would reject is
// refused as caller input before a request is built.
func TestPollVoteFormRefusesBadVotes(t *testing.T) {
	finished, voted := openPoll(), openPoll()
	finished.Finished = true
	voted.SelectedChoice = 1
	cases := []struct {
		name   string
		poll   *Poll
		choice int
	}{
		{"no poll", nil, 1},
		{"finished poll", finished, 1},
		{"already voted", voted, 2},
		{"choice zero", openPoll(), 0},
		{"negative choice", openPoll(), -1},
		{"choice past the options", openPoll(), 4},
		{"choice past any poll", openPoll(), 1 << 20},
	}
	for _, c := range cases {
		form, err := pollVoteForm("20", c.poll, c.choice)
		if !errors.Is(err, ErrBadInput) || form != nil {
			t.Errorf("%s: form %v err %v, want no form and ErrBadInput", c.name, form, err)
		}
	}
}

// TestPollVoteFormRefusesCardWithoutURI checks a poll whose card uri is not a
// card:// reference is never sent, and is not blamed on the caller.
func TestPollVoteFormRefusesCardWithoutURI(t *testing.T) {
	p := openPoll()
	p.CardURI = "https://example.com/card"
	form, err := pollVoteForm("20", p, 1)
	if err == nil || errors.Is(err, ErrBadInput) || form != nil {
		t.Errorf("form %v err %v, want no form and a non-input error", form, err)
	}
}

// TestVotePollRefusesNonNumericID checks a tweet id that is not a number is
// refused before any read: the client has no session, so a request would panic.
func TestVotePollRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "abc", "20/../1", "20,1", "-20"} {
		_, err := (&XClient{}).VotePoll(id, 1)
		if !errors.Is(err, ErrBadInput) {
			t.Errorf("id %q: err %v, want ErrBadInput", id, err)
		}
	}
}
