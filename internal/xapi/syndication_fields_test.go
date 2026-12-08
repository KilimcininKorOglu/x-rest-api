package xapi

import (
	"encoding/json"
	"testing"
)

// synFull is a synthetic syndication reply in the measured shape: a reply with
// entities, a photo, a video, a GIF and a summary card.
const synFull = `{
  "__typename":"Tweet","id_str":"1001","text":"hello #golang @bob https://t.co/abc $ACME",
  "lang":"en","favorite_count":7,"conversation_count":3,
  "user":{"id_str":"2002","screen_name":"alice","name":"Alice Example"},
  "in_reply_to_status_id_str":"900","in_reply_to_user_id_str":"2003","in_reply_to_screen_name":"bob",
  "parent":{"id_str":"900","text":"the parent","user":{"id_str":"2003","screen_name":"bob"}},
  "entities":{
    "hashtags":[{"text":"golang","indices":[6,13]}],
    "symbols":[{"text":"ACME","indices":[36,41]}],
    "user_mentions":[{"id_str":"2003","screen_name":"bob","name":"Bob Example","indices":[14,18]}],
    "urls":[{"url":"https://t.co/abc","expanded_url":"https://example.com/post","display_url":"example.com/post","indices":[19,35]}]
  },
  "mediaDetails":[
    {"type":"photo","media_url_https":"https://pbs.twimg.com/media/photo1.jpg","ext_alt_text":"a red door"},
    {"type":"video","media_url_https":"https://pbs.twimg.com/thumb/video1.jpg",
     "video_info":{"duration_millis":51930,"variants":[
       {"content_type":"application/x-mpegURL","url":"https://video.twimg.com/v1.m3u8"},
       {"content_type":"video/mp4","bitrate":832000,"url":"https://video.twimg.com/v1-low.mp4"},
       {"content_type":"video/mp4","bitrate":2176000,"url":"https://video.twimg.com/v1-high.mp4"}]}},
    {"type":"animated_gif","media_url_https":"https://pbs.twimg.com/thumb/gif1.jpg",
     "video_info":{"variants":[{"content_type":"video/mp4","bitrate":0,"url":"https://video.twimg.com/gif1.mp4"}]}}
  ],
  "card":{"name":"summary","url":"https://t.co/card","card_platform":{},
    "binding_values":{
      "title":{"type":"STRING","string_value":"Example title"},
      "description":{"type":"STRING","string_value":"Example description"},
      "card_url":{"type":"STRING","string_value":"https://t.co/card"}}}
}`

func synDecode(t *testing.T, raw string) *Tweet {
	t.Helper()
	var st synTweet
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return synTweetToModel(st)
}

// TestSynTweetReplyAndEntities checks the top-level fields x.com sends on a
// reply: the author id, the in_reply_to fields and the three entity lists.
func TestSynTweetReplyAndEntities(t *testing.T) {
	tw := synDecode(t, synFull)
	if len(tw.Mentions) != 1 || len(tw.Links) != 1 || len(tw.Hashtags) != 1 || len(tw.Cashtags) != 1 {
		t.Fatalf("entities: hashtags=%v cashtags=%v mentions=%v links=%v", tw.Hashtags, tw.Cashtags, tw.Mentions, tw.Links)
	}
	checkFields(t, []fieldCheck{
		{"AuthorID", tw.AuthorID, "2002"},
		{"Text", tw.Text, "hello #golang @bob https://t.co/abc $ACME"},
		{"InReplyToTweetID", tw.InReplyToTweetID, "900"},
		{"InReplyToUserID", tw.InReplyToUserID, "2003"},
		{"InReplyToScreenName", tw.InReplyToScreenName, "bob"},
		{"Hashtag", tw.Hashtags[0], "golang"},
		{"Cashtag", tw.Cashtags[0], "ACME"},
		{"Mention", tw.Mentions[0], UserRef{RestID: "2003", ScreenName: "bob", Name: "Bob Example"}},
		{"Link", tw.Links[0], TextLink{URL: "https://example.com/post", Text: "example.com/post", TCoURL: "https://t.co/abc"}},
	})
}

// TestSynTweetMedia checks mediaDetails: the photo keeps its alt text, the
// video's default url is the highest-bitrate mp4 among all its variants, and
// the GIF keeps its single mp4.
func TestSynTweetMedia(t *testing.T) {
	tw := synDecode(t, synFull)
	if tw.Media == nil || len(tw.Media.Photos) != 1 || len(tw.Media.Videos) != 1 || len(tw.Media.Animated) != 1 {
		t.Fatalf("Media = %+v, want one photo, one video and one GIF", tw.Media)
	}
	v := tw.Media.Videos[0]
	checkFields(t, []fieldCheck{
		{"photo url", tw.Media.Photos[0].URL, "https://pbs.twimg.com/media/photo1.jpg"},
		{"photo alt", tw.Media.Photos[0].AltText, "a red door"},
		{"video thumbnail", v.ThumbnailURL, "https://pbs.twimg.com/thumb/video1.jpg"},
		{"video duration", v.DurationMS, 51930},
		{"video variants", len(v.Variants), 3},
		{"video url", v.URL, "https://video.twimg.com/v1-high.mp4"},
		{"gif url", tw.Media.Animated[0].VideoURL, "https://video.twimg.com/gif1.mp4"},
		{"gif thumbnail", tw.Media.Animated[0].ThumbnailURL, "https://pbs.twimg.com/thumb/gif1.jpg"},
	})
}

// TestSynTweetCard checks the flat syndication card maps like a GraphQL one.
func TestSynTweetCard(t *testing.T) {
	tw := synDecode(t, synFull)
	if tw.Card == nil {
		t.Fatal("Card = nil")
	}
	checkFields(t, []fieldCheck{
		{"type", tw.Card.Type, "summary"},
		{"title", tw.Card.Title, "Example title"},
		{"description", tw.Card.Description, "Example description"},
		{"url", tw.Card.URL, "https://t.co/card"},
	})
}

// TestSynTweetPoll checks a flat poll card: labels, vote counts sent as
// strings, the final flag and the card:// uri.
func TestSynTweetPoll(t *testing.T) {
	tw := synDecode(t, `{"id_str":"1001","user":{"screen_name":"alice"},
	  "card":{"name":"poll2choice_text_only","url":"card://5005","binding_values":{
	    "choice1_label":{"type":"STRING","string_value":"Yes"},"choice1_count":{"type":"STRING","string_value":"12"},
	    "choice2_label":{"type":"STRING","string_value":"No"},"choice2_count":{"type":"STRING","string_value":"4"},
	    "counts_are_final":{"type":"BOOLEAN","boolean_value":true}}}}`)
	if tw.Card == nil || tw.Card.Poll == nil || len(tw.Card.Poll.Options) != 2 {
		t.Fatalf("Card = %+v, want a two-choice poll", tw.Card)
	}
	p := tw.Card.Poll
	checkFields(t, []fieldCheck{
		{"type", tw.Card.Type, "poll"},
		{"option 1", p.Options[0], PollOption{Label: "Yes", Votes: 12}},
		{"option 2", p.Options[1], PollOption{Label: "No", Votes: 4}},
		{"finished", p.Finished, true},
		{"card uri", p.CardURI, "card://5005"},
		{"card name", p.CardName, "poll2choice_text_only"},
	})
}

// TestSynTweetHostileShapes feeds blocks of the wrong type. Each one is dropped
// and the rest of the tweet still maps.
func TestSynTweetHostileShapes(t *testing.T) {
	tw := synDecode(t, `{"id_str":"1001","text":"hi","user":{"screen_name":"alice"},
	  "mediaDetails":"not a list","card":{},"entities":[1,2]}`)
	checkFields(t, []fieldCheck{
		{"RestID", tw.RestID, "1001"},
		{"Media", tw.Media == nil, true},
		{"Card", tw.Card == nil, true},
		{"Hashtags", len(tw.Hashtags), 0},
		{"Mentions", len(tw.Mentions), 0},
		{"Links", len(tw.Links), 0},
	})
}
