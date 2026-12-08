package xapi

import "testing"

// communityResults is the community_results block measured live on community
// timelines, TweetDetail and TweetResultByRestId: the Community carries only
// its id_str and the viewer's moderation state, never its name.
func communityResults(id string) string {
	return `"community_results":{"result":{"__typename":"Community","id_str":` + id +
		`,"viewer_relationship":{"moderation_state":{"__typename":"CommunityUserDefaultModerationState"}}}}`
}

// TestParseTweetCommunityID checks the id of the Community a tweet was posted
// in is read from the tweet node, and that a value that is no numeric id, an
// empty result, or the block placed under legacy gives no id.
func TestParseTweetCommunityID(t *testing.T) {
	const head = `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"hello"`
	cases := []struct {
		name, legacy, node, want string
	}{
		{"community tweet", ``, `,` + communityResults(`"71"`), "71"},
		{"no community", ``, ``, ""},
		{"path in id", ``, `,` + communityResults(`"../1"`), ""},
		{"number, not string", ``, `,` + communityResults(`71`), ""},
		{"empty result", ``, `,"community_results":{"result":{}}`, ""},
		{"under legacy", `,` + communityResults(`"71"`), ``, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tw := parseTweet(tweetResult(t, head+c.legacy+`}`+c.node+`}`))
			if tw == nil {
				t.Fatal("parseTweet returned nil")
			}
			checkFields(t, []fieldCheck{{"CommunityID", tw.CommunityID, c.want}})
		})
	}
}

// TestParseTweetCommunityIDNested checks a quoted tweet keeps the Community it
// was posted in, not the one of the tweet that quotes it.
func TestParseTweetCommunityIDNested(t *testing.T) {
	raw := `{"__typename":"Tweet","rest_id":"2001","legacy":{"id_str":"2001","full_text":"look"},` +
		communityResults(`"71"`) + `,
	  "quoted_status_result":{"result":{"__typename":"Tweet","rest_id":"2003",
	    "legacy":{"id_str":"2003","full_text":"quoted"},` + communityResults(`"72"`) + `}}}`
	tw := parseTweet(tweetResult(t, raw))
	if tw == nil || tw.Quoted == nil {
		t.Fatalf("parseTweet = %+v; want a tweet with a quoted tweet", tw)
	}
	checkFields(t, []fieldCheck{
		{"CommunityID", tw.CommunityID, "71"},
		{"Quoted.CommunityID", tw.Quoted.CommunityID, "72"},
	})
}
